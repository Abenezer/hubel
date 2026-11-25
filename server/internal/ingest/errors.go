package ingest

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrRunSourceMismatch = errors.New("run belongs to another source")
	ErrRunNotRetryable   = errors.New("run cannot be retried")
	ErrPermanent         = errors.New("permanent")
	ErrRateLimited       = errors.New("rate limited")
	ErrTransient         = errors.New("transient")
	ErrRobotsDisallowed  = errors.New("robots disallowed")
)

// HTTPError describes a non-success HTTP response. It unwraps to the sentinel
// the fetch driver and run loop classify it by.
type HTTPError struct {
	Code     int
	URL      string
	Body     string
	Attempts int
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("http %d for %s", e.Code, e.URL)
}

// Unwrap maps the status code to the shared classification sentinels.
func (e *HTTPError) Unwrap() error {
	switch {
	case e.Code == 204, e.Code == 404, e.Code == 410:
		return ErrNotFound
	case e.Code == 401, e.Code == 403, e.Code == 417, e.Code == 429:
		return ErrRateLimited
	case e.Code >= 500 && e.Code <= 599:
		return ErrTransient
	case e.Code >= 400 && e.Code <= 499:
		return ErrPermanent
	default:
		return nil
	}
}
