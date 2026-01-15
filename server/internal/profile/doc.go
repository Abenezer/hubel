// Package profile contains the domain logic for editable business profiles
// used by the Business Onboarding wizard.
//
// It is responsible for:
//   - Managing profile draft state and persistence
//   - Computing profile completion percentages and sections
//   - Enforcing publish gating rules (owner-only, >= 50% completion)
//
// See specs/002-business-onboarding/data-model.md for the data model and
// specs/002-business-onboarding/tasks.md for the implementation plan.
package profile

