package etrade

import (
	"errors"
	"fmt"
	"strings"

	"hubel/server/internal/ingest"
)

// The etrade source classifies failures with the shared fetch sentinels so the
// worker and the shared fetch client agree on what is retryable, absent, or a
// rate-limit pause.
var (
	ErrNotFound    = ingest.ErrNotFound
	ErrRateLimited = ingest.ErrRateLimited
	ErrTransient   = ingest.ErrTransient
	ErrPermanent   = ingest.ErrPermanent

	// ErrInvalidRecord marks a portal payload that cannot become a business
	// (empty name or registration number, unparseable date). The worker records
	// the TIN as skipped rather than retrying forever.
	ErrInvalidRecord = errors.New("invalid etrade record")
)

// StatusError carries the portal's HTTP status and a short body while still
// unwrapping to the shared sentinel, so tests and the worker can use errors.Is.
type StatusError struct {
	Code int
	Body string
	err  error
}

func (e *StatusError) Error() string {
	body := strings.TrimSpace(e.Body)
	if e.Code > 0 {
		return fmt.Sprintf("etrade: http %d: %s", e.Code, body)
	}
	return fmt.Sprintf("etrade: %s", body)
}

func (e *StatusError) Unwrap() error { return e.err }
