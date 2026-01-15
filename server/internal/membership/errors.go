package membership

import "errors"

var (
	// ErrNotMember indicates that the current user has no membership for the business.
	ErrNotMember = errors.New("user is not a member of this business")

// ErrNotOwner indicates that the current user is not an owner for the business.
	ErrNotOwner = errors.New("user is not an owner of this business")

	// ErrCannotPublish indicates that the current user is not allowed to publish
	// the profile for the business.
	ErrCannotPublish = errors.New("user is not allowed to publish this profile")
)

