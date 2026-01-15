// Package membership contains the domain logic for business membership and
// claim workflows used by the Business Onboarding feature.
//
// It is responsible for:
//   - Handling membership_claims (requesting and reviewing business claims)
//   - Managing memberships (owner/admin/editor/viewer roles per business)
//   - Providing authorization helpers consumed by HTTP middleware/handlers
//
// See specs/002-business-onboarding/data-model.md for the data model and
// specs/002-business-onboarding/tasks.md for the implementation plan.
package membership

