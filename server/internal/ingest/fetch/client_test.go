package fetch

import (
	"compress/gzip"
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

const testUserAgent = "HubelBot/1.0 (+https://hubel.example/bot)"

// fakeClock records sleeps and advances its own time so tests never wait on
// real timers.
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)}
}

func (f *fakeClock) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *fakeClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sleeps = append(f.sleeps, d)
	f.now = f.now.Add(d)
	return nil
}

func (f *fakeClock) Sleeps() []time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]time.Duration, len(f.sleeps))
	copy(out, f.sleeps)
	return out
}

func (f *fakeClock) ResetSleeps() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sleeps = nil
}

func newTestClient(t *testing.T, srv *httptest.Server, mutate func(*Config)) (*Client, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	cfg := Config{
		UserAgent:             testUserAgent,
		Timeout:               5 * time.Second,
		MaxAttempts:           3,
		MaxConsecutiveBlocked: 5,
		PauseDuration:         time.Hour,
		Now:                   clock.Now,
		Sleep:                 clock.Sleep,
		HTTPClient:            srv.Client(),
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg), clock
}

func gzipBody(t *testing.T, body string) []byte {
	t.Helper()
	var buf strings.Builder
	zw := gzip.NewWriter(&buf)
	_, err := io.WriteString(zw, body)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return []byte(buf.String())
}

func containsDuration(values []time.Duration, want time.Duration) bool {
	return countDuration(values, want) > 0
}

func countDuration(values []time.Duration, want time.Duration) int {
	count := 0
	for _, v := range values {
		if v == want {
			count++
		}
	}
	return count
}

func TestSendsHonestUserAgentAndAcceptsGzip(t *testing.T) {
	compressed := gzipBody(t, "<html>ok</html>")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		assert.Equal(t, testUserAgent, r.Header.Get("User-Agent"))
		assert.Contains(t, strings.ToLower(r.Header.Get("Accept-Encoding")), "gzip")

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(compressed)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	resp, err := client.Get(context.Background(), srv.URL+"/")
	require.NoError(t, err)

	assert.Equal(t, "<html>ok</html>", string(resp.Body))
	assert.Equal(t, "text/html; charset=utf-8", resp.ContentType)
	assert.Equal(t, 1, resp.Attempts)
}

func TestEnforcesMinimumStartInterval(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, clock := newTestClient(t, srv, func(cfg *Config) {
		cfg.MinInterval = 2 * time.Second
	})

	_, err := client.Get(context.Background(), srv.URL+"/one")
	require.NoError(t, err)

	clock.ResetSleeps()
	_, err = client.Get(context.Background(), srv.URL+"/two")
	require.NoError(t, err)

	assert.True(t, containsDuration(clock.Sleeps(), 2*time.Second),
		"second request should wait the minimum start interval, slept %v", clock.Sleeps())
}

func TestRetriesTransientThenSucceeds(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, clock := newTestClient(t, srv, nil)
	resp, err := client.Get(context.Background(), srv.URL+"/")
	require.NoError(t, err)

	assert.Equal(t, int32(3), calls.Load())
	assert.Equal(t, 3, resp.Attempts)
	assert.True(t, containsDuration(clock.Sleeps(), time.Minute), "first retry delay: %v", clock.Sleeps())
	assert.True(t, containsDuration(clock.Sleeps(), 10*time.Minute), "second retry delay: %v", clock.Sleeps())
}

func Test404IsPermanentNotFound(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	_, err := client.Get(context.Background(), srv.URL+"/missing")
	require.Error(t, err)

	assert.True(t, errors.Is(err, ingest.ErrNotFound))
	var httpErr *ingest.HTTPError
	require.True(t, errors.As(err, &httpErr))
	assert.Equal(t, http.StatusNotFound, httpErr.Code)
	assert.Equal(t, 1, httpErr.Attempts)
	assert.Equal(t, int32(1), calls.Load(), "404 must not be retried")
}

func Test403PausesAfterFiveConsecutive(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		http.Error(w, "blocked", http.StatusForbidden)
	}))
	defer srv.Close()

	client, clock := newTestClient(t, srv, nil)

	for i := 0; i < 4; i++ {
		_, err := client.Get(context.Background(), srv.URL+"/page")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ingest.ErrRateLimited), "attempt %d: %v", i+1, err)
		assert.False(t, client.PausedUntil().After(clock.Now()),
			"must not pause before five consecutive blocks (after %d)", i+1)
	}

	_, err := client.Get(context.Background(), srv.URL+"/page")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ingest.ErrRateLimited))
	assert.True(t, client.PausedUntil().After(clock.Now()), "fifth consecutive 403 must pause")
	assert.Equal(t, time.Hour, client.PausedUntil().Sub(clock.Now()))
	assert.Equal(t, int32(5), calls.Load(), "401/403 must not be retried")
}

func TestErrorRateTripsBreaker(t *testing.T) {
	// The first 25 requests succeed, then every request fails. The breaker
	// looks at the most recent 50 requests, so it trips on the 51st request
	// when the window holds 26 failures (52%).
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) <= 25 {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>ok</html>")
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	client, clock := newTestClient(t, srv, func(cfg *Config) {
		cfg.MaxAttempts = 1
	})

	for i := 0; i < 25; i++ {
		_, err := client.Get(context.Background(), srv.URL+"/page")
		require.NoError(t, err)
	}
	for i := 0; i < 25; i++ {
		_, err := client.Get(context.Background(), srv.URL+"/page")
		require.Error(t, err)
		assert.True(t, errors.Is(err, ingest.ErrTransient), "attempt %d: %v", i+1, err)
	}
	assert.False(t, client.PausedUntil().After(clock.Now()), "exactly 50%% errors must not trip the breaker")

	_, err := client.Get(context.Background(), srv.URL+"/page")
	require.Error(t, err)
	assert.True(t, client.PausedUntil().After(clock.Now()), ">50%% errors in the last 50 requests must pause")
	assert.Equal(t, time.Hour, client.PausedUntil().Sub(clock.Now()))
}

func TestOffsiteRedirectIsPermanent(t *testing.T) {
	var offsiteCalls atomic.Int32
	offsite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		offsiteCalls.Add(1)
		_, _ = io.WriteString(w, "should not be reached")
	}))
	defer offsite.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, offsite.URL+"/landing", http.StatusFound)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	_, err := client.Get(context.Background(), srv.URL+"/page")
	require.Error(t, err)

	assert.True(t, errors.Is(err, ingest.ErrPermanent), "off-site redirect must be permanent: %v", err)
	assert.Equal(t, int32(0), offsiteCalls.Load(), "off-site host must not be contacted")
	var httpErr *ingest.HTTPError
	require.True(t, errors.As(err, &httpErr))
	assert.Equal(t, http.StatusFound, httpErr.Code)
	assert.Equal(t, 1, httpErr.Attempts)
}

func TestNonHTMLIsReturnedForCallerToReject(t *testing.T) {
	const payload = `{"challenge":true}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	resp, err := client.Get(context.Background(), srv.URL+"/page")
	require.NoError(t, err)
	assert.Equal(t, payload, string(resp.Body))
	assert.Contains(t, resp.ContentType, "application/json")
}

func TestSameHostRedirectCountsAttemptsAndPaces(t *testing.T) {
	var startCalls, finalCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			http.NotFound(w, r)
		case "/start":
			startCalls.Add(1)
			http.Redirect(w, r, "/final", http.StatusMovedPermanently)
		case "/final":
			finalCalls.Add(1)
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>ok</html>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, clock := newTestClient(t, srv, func(cfg *Config) {
		cfg.MinInterval = 3 * time.Second
	})

	resp, err := client.Get(context.Background(), srv.URL+"/start")
	require.NoError(t, err)

	assert.Equal(t, 2, resp.Attempts, "redirect hop must count as an HTTP attempt")
	assert.Equal(t, int32(1), startCalls.Load())
	assert.Equal(t, int32(1), finalCalls.Load())
	// One pacing sleep precedes /start (after robots.txt) and one precedes
	// /final, so the redirect hop is paced too.
	assert.Equal(t, 2, countDuration(clock.Sleeps(), 3*time.Second),
		"redirect hop must wait the minimum start interval, slept %v", clock.Sleeps())
}

func TestTooManyRedirectsReturnsPermanentWithAttempts(t *testing.T) {
	var pageCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		pageCalls.Add(1)
		http.Redirect(w, r, "/loop", http.StatusMovedPermanently)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	_, err := client.Get(context.Background(), srv.URL+"/loop")
	require.Error(t, err)

	assert.True(t, errors.Is(err, ingest.ErrPermanent), "got %v", err)
	var httpErr *ingest.HTTPError
	require.True(t, errors.As(err, &httpErr))
	assert.Equal(t, http.StatusMovedPermanently, httpErr.Code)
	assert.Equal(t, 10, httpErr.Attempts)
	assert.Equal(t, int32(10), pageCalls.Load())
}

// newIsolatedClient builds a client that does not inherit an httptest server's
// pre-trusted TLS configuration, so CAFile and InsecureSkipVerify are the only
// things that can make a self-signed certificate acceptable.
func newIsolatedClient(t *testing.T, mutate func(*Config)) *Client {
	t.Helper()
	clock := newFakeClock()
	cfg := Config{
		UserAgent:   testUserAgent,
		Timeout:     5 * time.Second,
		MaxAttempts: 1,
		Now:         clock.Now,
		Sleep:       clock.Sleep,
	}
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg)
}

func htmlHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/robots.txt" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html")
	_, _ = io.WriteString(w, "<html>ok</html>")
}

func TestDefaultHeadersAreApplied(t *testing.T) {
	defaults := map[string]string{
		"X-Clientid":      "client-42",
		"Referer":         "https://etrade.example/",
		"Accept-Language": "am-ET,am;q=0.9,en;q=0.8",
	}
	var robotsSawDefaults atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, want := range defaults {
			assert.Equalf(t, want, r.Header.Get(key), "%s header on %s", key, r.URL.Path)
		}
		if r.URL.Path == "/robots.txt" {
			robotsSawDefaults.Store(true)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, func(cfg *Config) {
		cfg.DefaultHeaders = defaults
	})
	resp, err := client.Get(context.Background(), srv.URL+"/page")
	require.NoError(t, err)
	assert.Equal(t, "<html>ok</html>", string(resp.Body))
	assert.True(t, robotsSawDefaults.Load(), "robots.txt request must carry the default headers")
}

func TestPerRequestHeaderWinsOverDefault(t *testing.T) {
	// A request that already carries a header keeps it.
	client := New(Config{
		DefaultHeaders: map[string]string{
			"X-Clientid": "default-client",
			"Referer":    "https://default.example/",
		},
	})
	req := httptest.NewRequest(http.MethodGet, "https://example.test/", nil)
	req.Header.Set("X-Clientid", "request-client")
	client.applyHeaders(req)
	assert.Equal(t, "request-client", req.Header.Get("X-Clientid"))
	assert.Equal(t, "https://default.example/", req.Header.Get("Referer"))

	// The headers the client sets for each request also beat the defaults.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		assert.Equal(t, testUserAgent, r.Header.Get("User-Agent"))
		assert.Contains(t, r.Header.Get("Accept"), "text/html")
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	pageClient, _ := newTestClient(t, srv, func(cfg *Config) {
		cfg.DefaultHeaders = map[string]string{
			"User-Agent": "DefaultBot/1.0",
			"Accept":     "text/plain",
		}
	})
	_, err := pageClient.Get(context.Background(), srv.URL+"/page")
	require.NoError(t, err)
}

func TestCAFileIsUsedForTLS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(htmlHandler))
	defer srv.Close()

	caFile := filepath.Join(t.TempDir(), "roots.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	require.NoError(t, os.WriteFile(caFile, certPEM, 0o600))

	client := newIsolatedClient(t, func(cfg *Config) {
		cfg.CAFile = caFile
	})
	resp, err := client.Get(context.Background(), srv.URL+"/page")
	require.NoError(t, err)
	assert.Equal(t, "<html>ok</html>", string(resp.Body))
}

func TestMissingCAFileFallsBackToSystemRoots(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(htmlHandler))
	defer srv.Close()

	client := newIsolatedClient(t, func(cfg *Config) {
		cfg.CAFile = filepath.Join(t.TempDir(), "does-not-exist.pem")
	})
	resp, err := client.Get(context.Background(), srv.URL+"/page")
	require.NoError(t, err, "a missing CA file must warn and fall back, not fail")
	assert.Equal(t, "<html>ok</html>", string(resp.Body))

	// Falling back to system roots still rejects a self-signed certificate.
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(htmlHandler))
	defer tlsSrv.Close()
	_, err = client.Get(context.Background(), tlsSrv.URL+"/page")
	require.Error(t, err)
}

func TestInsecureSkipVerifyIsOptIn(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(htmlHandler))
	defer srv.Close()

	strict := newIsolatedClient(t, nil)
	_, err := strict.Get(context.Background(), srv.URL+"/page")
	require.Error(t, err, "self-signed certificates must be rejected by default")

	relaxed := newIsolatedClient(t, func(cfg *Config) {
		cfg.InsecureSkipVerify = true
	})
	resp, err := relaxed.Get(context.Background(), srv.URL+"/page")
	require.NoError(t, err)
	assert.Equal(t, "<html>ok</html>", string(resp.Body))
}

func TestPostSendsJSONBodyAndHonoursRobots(t *testing.T) {
	var gotMethod, gotType, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		gotMethod = r.Method
		gotType = r.Header.Get("Content-Type")
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		gotBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"ok":true}}`)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	resp, err := client.Post(context.Background(), srv.URL+"/graphql", "application/json", []byte(`{"query":"{ ok }"}`))
	require.NoError(t, err)
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "application/json", gotType)
	assert.Equal(t, `{"query":"{ ok }"}`, gotBody)
	assert.Equal(t, `{"data":{"ok":true}}`, string(resp.Body))
	assert.Equal(t, "application/json", resp.ContentType)
}

func TestPostRespectsDisallowedRobots(t *testing.T) {
	var posted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			_, _ = io.WriteString(w, "User-agent: *\nDisallow: /v1/\n")
			return
		}
		posted.Store(true)
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	_, err := client.Post(context.Background(), srv.URL+"/v1/graphql", "application/json", []byte(`{}`))
	require.ErrorIs(t, err, ingest.ErrRobotsDisallowed)
	assert.False(t, posted.Load(), "a disallowed POST must never reach the server")
}

func TestResponseCountsAttempts(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) <= 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	resp, err := client.Get(context.Background(), srv.URL+"/")
	require.NoError(t, err)
	assert.Equal(t, 3, resp.Attempts)
	assert.Equal(t, int32(3), calls.Load())
}
