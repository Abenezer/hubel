// Package fetch is the shared polite HTTP client used by every ingestion
// source. It owns pacing, retries, the circuit breaker, robots.txt policy,
// gzip negotiation, body limits, and redirect safety. It performs no parsing
// and no persistence.
package fetch

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"hubel/server/internal/ingest"
)

const (
	defaultUserAgent = "HubelBot/1.0"

	defaultTimeout               = 30 * time.Second
	defaultMaxAttempts           = 3
	defaultMaxConsecutiveBlocked = 5
	defaultPauseDuration         = time.Hour

	maxBodyBytes   = 8 << 20 // 8 MiB
	maxRobotsBytes = 512 << 10

	errorWindow   = 50
	maxRedirects  = 10
	errorBodyTail = 512
)

// Config configures a Client. Zero values fall back to the documented
// defaults so a caller only has to supply the user agent and HTTP client.
type Config struct {
	UserAgent             string
	MinInterval           time.Duration
	Timeout               time.Duration
	MaxAttempts           int
	RetryDelays           []time.Duration // default 1m, 10m, 1h
	MaxConsecutiveBlocked int             // default 5
	PauseDuration         time.Duration   // default 1h
	Now                   func() time.Time
	Sleep                 func(context.Context, time.Duration) error
	HTTPClient            *http.Client

	// DefaultHeaders are added to every request, robots.txt included. A header
	// already present on the request wins.
	DefaultHeaders map[string]string
	// CAFile is a PEM certificate file appended to the system roots.
	CAFile string
	// InsecureSkipVerify disables certificate verification. Debug only.
	InsecureSkipVerify bool
}

// Client is a single-flight polite HTTP client. Requests are serialized so a
// process never has more than one request in flight, and start-to-start pacing
// is enforced across redirects, retries, and robots.txt lookups.
type Client struct {
	cfg        Config
	httpClient *http.Client
	transport  http.RoundTripper
	now        func() time.Time
	sleep      func(context.Context, time.Duration) error

	reqMu sync.Mutex // one in-flight Get per client

	stateMu            sync.Mutex
	lastStart          time.Time
	pausedUntil        time.Time
	consecutiveBlocked int
	history            []bool // true = failed attempt, most recent last
	robots             map[string][]robotsRule
}

// New returns a client with defaults applied.
func New(cfg Config) *Client {
	if cfg.UserAgent == "" {
		cfg.UserAgent = defaultUserAgent
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = defaultMaxAttempts
	}
	if len(cfg.RetryDelays) == 0 {
		cfg.RetryDelays = []time.Duration{time.Minute, 10 * time.Minute, time.Hour}
	}
	if cfg.MaxConsecutiveBlocked <= 0 {
		cfg.MaxConsecutiveBlocked = defaultMaxConsecutiveBlocked
	}
	if cfg.PauseDuration <= 0 {
		cfg.PauseDuration = defaultPauseDuration
	}

	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	sleep := cfg.Sleep
	if sleep == nil {
		sleep = sleepContext
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{}
	} else {
		clone := *httpClient
		httpClient = &clone
	}
	if httpClient.Timeout == 0 {
		httpClient.Timeout = cfg.Timeout
	}

	transport := httpClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	transport = configureTransport(transport, cfg.CAFile, cfg.InsecureSkipVerify)
	httpClient.Transport = transport

	return &Client{
		cfg:        cfg,
		httpClient: httpClient,
		transport:  transport,
		now:        now,
		sleep:      sleep,
		robots:     make(map[string][]robotsRule),
	}
}

// configureTransport applies the client-wide TLS policy without mutating the
// caller's transport (or http.DefaultTransport).
func configureTransport(transport http.RoundTripper, caFile string, insecureSkipVerify bool) http.RoundTripper {
	if caFile == "" && !insecureSkipVerify {
		return transport
	}

	base, ok := transport.(*http.Transport)
	if !ok {
		log.Printf("fetch: cannot apply CAFile/InsecureSkipVerify to %T; using transport unchanged", transport)
		return transport
	}

	clone := base.Clone()
	tlsConfig := clone.TLSClientConfig
	if tlsConfig != nil {
		tlsConfig = tlsConfig.Clone()
	} else {
		tlsConfig = &tls.Config{}
	}
	if insecureSkipVerify {
		tlsConfig.InsecureSkipVerify = true //nolint:gosec // explicit debug-only opt-in
	}
	if caFile != "" {
		appendCAFile(tlsConfig, caFile)
	}
	clone.TLSClientConfig = tlsConfig
	return clone
}

// appendCAFile adds the PEM certificates in path to the roots the handshake
// trusts. A missing or unusable file is a warning: the handshake keeps the
// roots it already had, which are the system roots by default.
func appendCAFile(tlsConfig *tls.Config, path string) {
	pemData, err := os.ReadFile(path)
	if err != nil {
		log.Printf("fetch: read CA file %q: %v; falling back to system roots", path, err)
		return
	}

	roots := tlsConfig.RootCAs
	if roots == nil {
		systemRoots, err := x509.SystemCertPool()
		if err != nil || systemRoots == nil {
			log.Printf("fetch: system cert pool unavailable; using CA file only")
			roots = x509.NewCertPool()
		} else {
			roots = systemRoots
		}
	} else {
		roots = roots.Clone()
	}

	if !roots.AppendCertsFromPEM(pemData) {
		log.Printf("fetch: CA file %q contains no valid certificates; falling back to system roots", path)
		return
	}
	tlsConfig.RootCAs = roots
}

// applyHeaders copies the configured default headers onto req without
// overwriting a header the request already carries.
func (c *Client) applyHeaders(req *http.Request) {
	for key, value := range c.cfg.DefaultHeaders {
		if _, ok := req.Header[http.CanonicalHeaderKey(key)]; !ok {
			req.Header.Set(key, value)
		}
	}
}

// Get fetches rawURL, retrying the transient statuses and transport errors the
// policy permits. Every HTTP attempt is counted in Response.Attempts and in any
// *ingest.HTTPError it returns.
func (c *Client) Get(ctx context.Context, rawURL string) (ingest.Response, error) {
	return c.request(ctx, http.MethodGet, rawURL, "", nil)
}

// Post sends body to rawURL with the same pacing, robots, retry, and budget
// accounting as Get. It exists for sources whose discovery data is served by a
// JSON API rather than plain pages.
func (c *Client) Post(ctx context.Context, rawURL, contentType string, body []byte) (ingest.Response, error) {
	return c.request(ctx, http.MethodPost, rawURL, contentType, body)
}

// request performs one logical fetch. logicalAttempts counts retries; httpCalls
// counts every actual request including redirect hops.
func (c *Client) request(ctx context.Context, method, rawURL, contentType string, body []byte) (ingest.Response, error) {
	var resp ingest.Response

	target, err := url.Parse(rawURL)
	if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
		return resp, fmt.Errorf("fetch: invalid url %q: %w", rawURL, ingest.ErrPermanent)
	}

	c.reqMu.Lock()
	defer c.reqMu.Unlock()

	if err := c.waitPause(ctx); err != nil {
		return resp, err
	}
	if err := c.checkRobots(ctx, target); err != nil {
		return resp, err
	}

	logicalAttempts := 0
	httpCalls := 0
	for {
		if err := c.waitPause(ctx); err != nil {
			return resp, err
		}

		logicalAttempts++
		result, err := c.doOnce(ctx, target, method, contentType, body, &httpCalls)
		if err != nil {
			if ctx.Err() != nil {
				return resp, ctx.Err()
			}
			if errors.Is(err, errBodyTooLarge) {
				c.record(true, false)
				return resp, fmt.Errorf("fetch %s: %v: %w", target, err, ingest.ErrPermanent)
			}
			if errors.Is(err, ingest.ErrPermanent) {
				c.record(true, false)
				return resp, err
			}

			c.record(true, false)
			if isRetryableError(err) && logicalAttempts < c.cfg.MaxAttempts {
				if sleepErr := c.sleep(ctx, c.retryDelay(logicalAttempts, 0)); sleepErr != nil {
					return resp, sleepErr
				}
				continue
			}
			return resp, fmt.Errorf("fetch %s after %d HTTP attempts: %v: %w", target, httpCalls, err, ingest.ErrTransient)
		}

		if result.redirect != nil {
			c.record(true, false)
			return resp, &permanentHTTPError{HTTPError: &ingest.HTTPError{
				Code:     result.status,
				URL:      result.finalURL,
				Body:     result.redirect.reason,
				Attempts: httpCalls,
			}}
		}

		switch {
		case result.status == http.StatusUnauthorized || result.status == http.StatusForbidden:
			c.record(true, true)
			return resp, c.httpError(result, httpCalls)

		case result.status == http.StatusExpectationFailed:
			c.record(true, true)
			c.pauseFor(result.retryAfter)
			return resp, c.httpError(result, httpCalls)

		case result.status == http.StatusTooManyRequests:
			c.record(true, true)
			if logicalAttempts < c.cfg.MaxAttempts {
				if sleepErr := c.sleep(ctx, c.retryDelay(logicalAttempts, result.retryAfter)); sleepErr != nil {
					return resp, sleepErr
				}
				continue
			}
			c.pauseFor(result.retryAfter)
			return resp, c.httpError(result, httpCalls)

		case result.status >= 500 && result.status <= 599:
			c.record(true, false)
			if logicalAttempts < c.cfg.MaxAttempts {
				if sleepErr := c.sleep(ctx, c.retryDelay(logicalAttempts, result.retryAfter)); sleepErr != nil {
					return resp, sleepErr
				}
				continue
			}
			return resp, c.httpError(result, httpCalls)

		case result.status == http.StatusNoContent || result.status == http.StatusNotFound || result.status == http.StatusGone:
			c.record(false, false)
			return resp, c.httpError(result, httpCalls)

		case result.status >= 300 && result.status <= 399:
			c.record(true, false)
			return resp, &permanentHTTPError{HTTPError: c.httpError(result, httpCalls)}

		case result.status >= 400 && result.status <= 499:
			c.record(true, false)
			return resp, c.httpError(result, httpCalls)

		case result.status >= 200 && result.status <= 299:
			c.record(false, false)
			return ingest.Response{
				StatusCode:  result.status,
				Body:        result.body,
				ContentType: result.contentType,
				FinalURL:    result.finalURL,
				Attempts:    httpCalls,
			}, nil

		default:
			c.record(true, false)
			return resp, c.httpError(result, httpCalls)
		}
	}
}

// Pause blocks all future requests until at least d from now. A shorter pause
// never shortens a longer one that is already active.
func (c *Client) Pause(d time.Duration) {
	if d <= 0 {
		return
	}
	until := c.now().Add(d)
	c.stateMu.Lock()
	if until.After(c.pausedUntil) {
		c.pausedUntil = until
	}
	c.stateMu.Unlock()
}

// PausedUntil reports the end of the active pause window, or the zero time when
// the client is not paused.
func (c *Client) PausedUntil() time.Time {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.pausedUntil
}

type attemptResult struct {
	status      int
	body        []byte
	contentType string
	finalURL    string
	retryAfter  time.Duration
	redirect    *redirectRejection
}

// pacingTransport applies the start-to-start interval and counts every actual
// HTTP request, including each same-host redirect hop, at the transport
// boundary. Requests issued by robots.txt use the unwrapped transport.
type pacingTransport struct {
	client *Client
	base   http.RoundTripper
	calls  *int
}

func (t *pacingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.client.pace(req.Context()); err != nil {
		return nil, err
	}
	*t.calls = *t.calls + 1
	return t.base.RoundTrip(req)
}

func (c *Client) doOnce(ctx context.Context, target *url.URL, method, contentType string, payload []byte, httpCalls *int) (attemptResult, error) {
	attemptCtx := ctx
	if c.cfg.Timeout > 0 {
		var cancel context.CancelFunc
		attemptCtx, cancel = context.WithTimeout(ctx, c.cfg.Timeout)
		defer cancel()
	}

	var reader io.Reader
	if len(payload) > 0 {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(attemptCtx, method, target.String(), reader)
	if err != nil {
		return attemptResult{}, fmt.Errorf("fetch: build request: %w", ingest.ErrPermanent)
	}
	c.applyHeaders(req)
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	req.Header.Set("Accept-Encoding", "gzip")
	if method == http.MethodGet {
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	} else {
		req.Header.Set("Accept", "application/json")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
	}

	httpClient := *c.httpClient
	httpClient.Transport = &pacingTransport{client: c, base: c.transport, calls: httpCalls}
	httpClient.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		code := http.StatusMovedPermanently
		if next.Response != nil {
			code = next.Response.StatusCode
		}
		if len(via) >= maxRedirects {
			return &redirectRejection{
				code:   code,
				to:     next.URL.String(),
				reason: fmt.Sprintf("stopped after %d redirects", maxRedirects),
			}
		}
		if !sameHost(next.URL.Host, target.Host) {
			return &redirectRejection{
				code:   code,
				to:     next.URL.String(),
				reason: "off-site redirect rejected",
			}
		}
		return nil
	}

	httpResp, err := httpClient.Do(req)
	if err != nil {
		var redirect *redirectRejection
		if errors.As(err, &redirect) {
			return attemptResult{
				status:   redirect.code,
				finalURL: redirect.to,
				redirect: redirect,
			}, nil
		}
		return attemptResult{}, err
	}
	defer httpResp.Body.Close()

	result := attemptResult{
		status:      httpResp.StatusCode,
		contentType: httpResp.Header.Get("Content-Type"),
		finalURL:    httpResp.Request.URL.String(),
		retryAfter:  parseRetryAfter(httpResp.Header.Get("Retry-After"), c.now()),
	}

	body, err := readBody(httpResp, maxBodyBytes)
	if err != nil {
		return attemptResult{}, err
	}
	result.body = body
	return result, nil
}

func (c *Client) waitPause(ctx context.Context) error {
	for {
		until := c.PausedUntil()
		wait := until.Sub(c.now())
		if wait <= 0 {
			return nil
		}
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (c *Client) pace(ctx context.Context) error {
	c.stateMu.Lock()
	last := c.lastStart
	c.stateMu.Unlock()

	if !last.IsZero() && c.cfg.MinInterval > 0 {
		if wait := c.cfg.MinInterval - c.now().Sub(last); wait > 0 {
			if err := c.sleep(ctx, wait); err != nil {
				return err
			}
		}
	}

	c.stateMu.Lock()
	c.lastStart = c.now()
	c.stateMu.Unlock()
	return nil
}

func (c *Client) retryDelay(attempt int, retryAfter time.Duration) time.Duration {
	idx := attempt - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(c.cfg.RetryDelays) {
		idx = len(c.cfg.RetryDelays) - 1
	}
	delay := c.cfg.RetryDelays[idx]
	if retryAfter > delay {
		delay = retryAfter
	}
	return delay
}

func (c *Client) pauseFor(retryAfter time.Duration) {
	delay := c.cfg.PauseDuration
	if retryAfter > delay {
		delay = retryAfter
	}
	c.Pause(delay)
}

func (c *Client) httpError(result attemptResult, attempts int) *ingest.HTTPError {
	body := result.body
	if len(body) > errorBodyTail {
		body = body[:errorBodyTail]
	}
	return &ingest.HTTPError{
		Code:     result.status,
		URL:      result.finalURL,
		Body:     string(body),
		Attempts: attempts,
	}
}

// record folds one attempt into the circuit-breaker state. blocked counts the
// consecutive 401/403/417/429 streak; failure counts the 50-request error
// window. Tripping either threshold pauses for PauseDuration.
func (c *Client) record(failure, blocked bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()

	if blocked {
		c.consecutiveBlocked++
	} else {
		c.consecutiveBlocked = 0
	}

	c.history = append(c.history, failure)
	if len(c.history) > errorWindow {
		c.history = c.history[len(c.history)-errorWindow:]
	}

	trip := c.consecutiveBlocked >= c.cfg.MaxConsecutiveBlocked
	if len(c.history) >= errorWindow {
		failures := 0
		for _, failed := range c.history {
			if failed {
				failures++
			}
		}
		if failures*2 > len(c.history) {
			trip = true
		}
	}

	if trip {
		until := c.now().Add(c.cfg.PauseDuration)
		if until.After(c.pausedUntil) {
			c.pausedUntil = until
		}
		c.consecutiveBlocked = 0
		c.history = nil
	}
}

func readBody(resp *http.Response, limit int64) ([]byte, error) {
	reader := io.Reader(resp.Body)
	gzipped := strings.Contains(strings.ToLower(resp.Header.Get("Content-Encoding")), "gzip")
	if gzipped && !resp.Uncompressed {
		gzipReader, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, &gzipError{err: err}
		}
		defer gzipReader.Close()
		reader = gzipReader
	}

	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		if gzipped {
			return nil, &gzipError{err: err}
		}
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errBodyTooLarge
	}
	return data, nil
}

func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if d := when.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	var gzipped *gzipError
	if errors.As(err, &gzipped) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func sameHost(a, b string) bool {
	a = strings.TrimSuffix(strings.ToLower(a), ".")
	b = strings.TrimSuffix(strings.ToLower(b), ".")
	return a == b
}

// redirectRejection reports a redirect the client refuses to follow. It is
// surfaced as a permanent HTTPError carrying the redirect status code and the
// true HTTP call count.
type redirectRejection struct {
	code   int
	to     string
	reason string
}

func (e *redirectRejection) Error() string {
	return fmt.Sprintf("%s: %s", e.reason, e.to)
}

// permanentHTTPError pairs an HTTP response with ErrPermanent for statuses that
// HTTPError.Unwrap cannot classify on its own (a 3xx). errors.As still finds
// the embedded *ingest.HTTPError.
type permanentHTTPError struct {
	*ingest.HTTPError
}

func (e *permanentHTTPError) Unwrap() []error {
	return []error{e.HTTPError, ingest.ErrPermanent}
}

type gzipError struct {
	err error
}

func (e *gzipError) Error() string {
	return "gzip: " + e.err.Error()
}

func (e *gzipError) Unwrap() error {
	return e.err
}

var errBodyTooLarge = errors.New("response body exceeds the 8 MiB limit")
