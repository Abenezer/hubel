package etrade

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/fetch"
)

const (
	defaultBaseURL  = "https://etrade.gov.et"
	defaultClientID = "hubel-crawler"
	defaultReferer  = "https://etrade.gov.et/business-license-checker"

	registrationPath = "/api/Registration/GetRegistrationInfoByTin/%s/en"
	licensePath      = "/api/BusinessMain/GetBusinessByLicenseNo"
)

// Portal is the two portal endpoints etrade needs.
type Portal interface {
	Registration(ctx context.Context, tin string) (*Registration, error)
	License(ctx context.Context, licenseNo, tin string) (*LicenseDetail, error)
}

// PortalConfig configures the shared fetch client for etrade and the portal
// URL builder. TLS, pacing, retries, and the daily budget stay in ingest/fetch.
type PortalConfig struct {
	BaseURL            string
	UserAgent          string
	ClientID           string
	Referer            string
	CAFile             string
	InsecureSkipVerify bool
	MinInterval        time.Duration
	Timeout            time.Duration
	MaxAttempts        int
}

// LicenseURL is the canonical provenance URL for a licence detail record.
func LicenseURL(licenseNo, tin string) string {
	return LicenseURLFor(defaultBaseURL, licenseNo, tin)
}

// LicenseURLFor is LicenseURL against an explicit base, so a staging crawler
// records staging provenance instead of production URLs.
func LicenseURLFor(base, licenseNo, tin string) string {
	q := url.Values{}
	q.Set("LicenseNo", licenseNo)
	q.Set("Tin", tin)
	q.Set("Lang", "en")
	return normalizeBase(base) + licensePath + "?" + q.Encode()
}

// RegistrationURL is the canonical provenance URL for a registration record.
func RegistrationURL(tin string) string {
	return RegistrationURLFor(defaultBaseURL, tin)
}

// RegistrationURLFor is RegistrationURL against an explicit base.
func RegistrationURLFor(base, tin string) string {
	return normalizeBase(base) + fmt.Sprintf(registrationPath, url.PathEscape(tin))
}

func normalizeBase(base string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return defaultBaseURL
	}
	return base
}

// NewFetcher builds the shared fetcher with etrade's headers and TLS roots.
// This is the only place etrade's request headers are set.
func NewFetcher(cfg PortalConfig) *fetch.Client {
	clientID := cfg.ClientID
	if strings.TrimSpace(clientID) == "" {
		clientID = defaultClientID
	}
	referer := cfg.Referer
	if strings.TrimSpace(referer) == "" {
		referer = defaultReferer
	}
	if cfg.InsecureSkipVerify {
		log.Printf("etrade: ETRADE_INSECURE_SKIP_VERIFY is enabled; TLS certificate verification is DISABLED (debug only)")
	}

	return fetch.New(fetch.Config{
		UserAgent:          cfg.UserAgent,
		MinInterval:        cfg.MinInterval,
		Timeout:            cfg.Timeout,
		MaxAttempts:        cfg.MaxAttempts,
		CAFile:             cfg.CAFile,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
		DefaultHeaders: map[string]string{
			"accept":          "application/json, text/plain, */*",
			"accept-language": "en-GB,en-US;q=0.9",
			"x-clientid":      clientID,
			"referer":         referer,
		},
	})
}

// PortalClient calls the portal through the shared fetcher.
type PortalClient struct {
	fetch        ingest.Fetcher
	base         string
	lastAttempts atomic.Int32
}

func NewPortal(fetcher ingest.Fetcher, cfg PortalConfig) *PortalClient {
	return &PortalClient{
		fetch: fetcher,
		base:  normalizeBase(cfg.BaseURL),
	}
}

// Registration fetches the registration summary. Dates are Gregorian because
// the path always asks for /en.
func (p *PortalClient) Registration(ctx context.Context, tin string) (*Registration, error) {
	var out Registration
	path := fmt.Sprintf(registrationPath, url.PathEscape(tin))
	if err := p.get(ctx, path, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// License fetches the detail that carries address, phone, and status.
func (p *PortalClient) License(ctx context.Context, licenseNo, tin string) (*LicenseDetail, error) {
	q := url.Values{}
	q.Set("LicenseNo", licenseNo)
	q.Set("Tin", tin)
	q.Set("Lang", "en")

	var out LicenseDetail
	if err := p.get(ctx, licensePath, q, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (p *PortalClient) get(ctx context.Context, path string, q url.Values, out any) error {
	raw := p.base + path
	if len(q) > 0 {
		raw += "?" + q.Encode()
	}

	resp, err := p.fetch.Get(ctx, raw)
	if err != nil {
		attempts := 1
		var httpErr *ingest.HTTPError
		if errors.As(err, &httpErr) && httpErr.Attempts > 0 {
			attempts = httpErr.Attempts
		}
		p.lastAttempts.Store(int32(attempts))
		return classify(err)
	}
	p.lastAttempts.Store(int32(maxInt(1, resp.Attempts)))
	if resp.StatusCode == http.StatusNoContent {
		return ErrNotFound
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		// A 200 with a truncated or HTML body is transient, not a permanent
		// statement about the TIN.
		return fmt.Errorf("etrade: decode %s: %w: %w", path, err, ErrTransient)
	}
	return nil
}

func classify(err error) error {
	var httpErr *ingest.HTTPError
	if errors.As(err, &httpErr) {
		return &StatusError{Code: httpErr.Code, Body: httpErr.Body, err: err}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &StatusError{Body: err.Error(), err: err}
}

// LastAttempts reports the HTTP calls made by the most recent portal request,
// including shared-fetcher retries. The worker counts those against the daily
// budget.
func (p *PortalClient) LastAttempts() int { return int(p.lastAttempts.Load()) }

func httpAttempts(portal Portal) int {
	if counter, ok := portal.(interface{ LastAttempts() int }); ok {
		if n := counter.LastAttempts(); n > 0 {
			return n
		}
	}
	return 1
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
