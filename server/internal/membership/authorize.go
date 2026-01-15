package membership

import "github.com/google/uuid"

// IsOwner returns true if the user has an owner membership for the given business.
func IsOwner(memberships []Membership, businessID uuid.UUID, userID string) bool {
	for _, m := range memberships {
		if m.BusinessID == businessID && m.UserID == userID && m.Role == RoleOwner {
			return true
		}
	}

	return false
}

// CanEditProfile returns true if the user is allowed to edit a business profile.
//
// Editing is permitted for owners, admins, and editors.
func CanEditProfile(memberships []Membership, businessID uuid.UUID, userID string) bool {
	for _, m := range memberships {
		if m.BusinessID != businessID || m.UserID != userID {
			continue
		}

		switch m.Role {
		case RoleOwner, RoleAdmin, RoleEditor:
			return true
		}
	}

	return false
}

// CanPublishProfile returns true if the user is allowed to publish a profile.
//
// Per data-model.md, only an owner (or admin override) may publish.
func CanPublishProfile(memberships []Membership, businessID uuid.UUID, userID string) bool {
	for _, m := range memberships {
		if m.BusinessID != businessID || m.UserID != userID {
			continue
		}

		if m.Role == RoleOwner || m.Role == RoleAdmin {
			return true
		}
	}

	return false
}

