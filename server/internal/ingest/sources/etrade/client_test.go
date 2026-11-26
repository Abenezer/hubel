package etrade

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPortal starts an httptest server that answers robots.txt with 404 and
// every other request with the supplied status/body.
func testPortal(t *testing.T, status int, body string) (*PortalClient, *atomic.Int32) {
	t.Helper()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)

	cfg := PortalConfig{
		BaseURL:     srv.URL,
		UserAgent:   "HubelBot/1.0",
		ClientID:    "hubel-crawler",
		MinInterval: 0,
		MaxAttempts: 1,
		Timeout:     5 * time.Second,
	}
	return NewPortal(NewFetcher(cfg), cfg), &calls
}

func TestRegistrationUsesEnglishAndHeaders(t *testing.T) {
	var gotPath, gotUA, gotClientID, gotReferer, gotAcceptLanguage string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		gotPath = r.URL.Path
		gotUA = r.UserAgent()
		gotClientID = r.Header.Get("x-clientid")
		gotReferer = r.Header.Get("referer")
		gotAcceptLanguage = r.Header.Get("accept-language")
		_ = json.NewEncoder(w).Encode(Registration{Tin: "0000000000", BusinessName: "TEST"})
	}))
	t.Cleanup(srv.Close)

	cfg := PortalConfig{
		BaseURL:     srv.URL,
		UserAgent:   "HubelBot/1.0",
		ClientID:    "hubel-crawler",
		MinInterval: 0,
		MaxAttempts: 1,
	}
	p := NewPortal(NewFetcher(cfg), cfg)

	reg, err := p.Registration(context.Background(), "0000000000")
	require.NoError(t, err)
	require.NotNil(t, reg)

	assert.Equal(t, "/api/Registration/GetRegistrationInfoByTin/0000000000/en", gotPath)
	assert.Equal(t, "HubelBot/1.0", gotUA)
	assert.Equal(t, "hubel-crawler", gotClientID)
	assert.Equal(t, "https://etrade.gov.et/business-license-checker", gotReferer)
	assert.Contains(t, gotAcceptLanguage, "en-GB")
}

func TestLicenseUsesQueryParams(t *testing.T) {
	var gotQuery map[string]string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		gotQuery = map[string]string{
			"LicenseNo": q.Get("LicenseNo"),
			"Tin":       q.Get("Tin"),
			"Lang":      q.Get("Lang"),
		}
		_ = json.NewEncoder(w).Encode(LicenseDetail{LicenceNumber: "AACATB/14/673/43371532/2018", Status: 1})
	}))
	t.Cleanup(srv.Close)

	cfg := PortalConfig{BaseURL: srv.URL, UserAgent: "HubelBot/1.0", ClientID: "hubel-crawler", MaxAttempts: 1}
	p := NewPortal(NewFetcher(cfg), cfg)

	detail, err := p.License(context.Background(), "AACATB/14/673/43371532/2018", "0036747459")
	require.NoError(t, err)
	require.NotNil(t, detail)
	assert.Equal(t, 1, detail.Status)
	assert.Equal(t, map[string]string{
		"LicenseNo": "AACATB/14/673/43371532/2018",
		"Tin":       "0036747459",
		"Lang":      "en",
	}, gotQuery)
}

func Test204IsErrNotFound(t *testing.T) {
	p, _ := testPortal(t, http.StatusNoContent, "")
	_, err := p.Registration(context.Background(), "0000000000")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrNotFound), "got %v", err)
}

func Test417IsErrRateLimited(t *testing.T) {
	p, _ := testPortal(t, http.StatusExpectationFailed, "Invalid referer headerr")
	_, err := p.Registration(context.Background(), "0000000000")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrRateLimited), "got %v", err)

	var statusErr *StatusError
	require.ErrorAs(t, err, &statusErr)
	assert.Equal(t, http.StatusExpectationFailed, statusErr.Code)
}

func Test500IsErrTransient(t *testing.T) {
	p, calls := testPortal(t, http.StatusInternalServerError, "oops")
	_, err := p.Registration(context.Background(), "0000000000")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrTransient), "got %v", err)
	assert.EqualValues(t, 1, calls.Load())
}

func TestMalformed200IsTransient(t *testing.T) {
	p, _ := testPortal(t, http.StatusOK, "{")
	_, err := p.Registration(context.Background(), "0000000000")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrTransient), "got %v", err)
}

func TestProvenanceURLsFollowConfiguredBase(t *testing.T) {
	assert.Equal(t,
		"https://staging.example/api/Registration/GetRegistrationInfoByTin/0036747459/en",
		RegistrationURLFor("https://staging.example/", "0036747459"))

	license := LicenseURLFor("https://staging.example", "AACATB/14/673/43371532/2018", "0036747459")
	assert.Contains(t, license, "https://staging.example/api/BusinessMain/GetBusinessByLicenseNo?")
	assert.Equal(t, "https://etrade.gov.et", normalizeBase(""))
}

func TestBuildRecordUsesConfiguredBaseForProvenance(t *testing.T) {
	reg := fixture[Registration](t, "reg_sole_proprietor.json")
	rec, err := BuildRecord(reg, nil, legalTypes(), "https://staging.example")
	require.NoError(t, err)
	assert.Equal(t,
		"https://staging.example/api/Registration/GetRegistrationInfoByTin/0036747459/en",
		rec.SourceURL)
}
