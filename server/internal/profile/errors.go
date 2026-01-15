package profile

import "errors"

var (
	// ErrProfileNotFound indicates that no profile exists for the requested business.
	ErrProfileNotFound = errors.New("profile not found")

	// ErrPublishNotAllowed indicates that publish preconditions are not met
	// (e.g., completion < 50% or user is not a verified owner).
	ErrPublishNotAllowed = errors.New("publish not allowed")

	// ErrVersionConflict indicates an optimistic concurrency conflict when
	// updating a profile (If-Match / ETag mismatch).
	ErrVersionConflict = errors.New("profile version conflict")
)

