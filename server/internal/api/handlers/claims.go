// Package handlers contains HTTP handlers for the Business Registry API.
package handlers

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"
)

// ClaimsHandler will handle membership claim HTTP endpoints.
//
// Phase 2 only wires routes and provides Not Implemented stubs so that
// contracts can be exercised; full implementations are added in later phases
// (see specs/002-business-onboarding/tasks.md).
type ClaimsHandler struct{}

// NewClaimsHandler creates a new ClaimsHandler instance.
func NewClaimsHandler() *ClaimsHandler {
	return &ClaimsHandler{}
}

// RequestClaim handles POST /businesses/{businessId}/claim
func (h *ClaimsHandler) RequestClaim(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("RequestClaim called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "business claim endpoint not implemented yet")
}

// ListMyClaims handles GET /claims/me
func (h *ClaimsHandler) ListMyClaims(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("ListMyClaims called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "list my claims endpoint not implemented yet")
}

// ReviewClaim handles POST /admin/claims/{claimId}/review
func (h *ClaimsHandler) ReviewClaim(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("ReviewClaim called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "admin claim review endpoint not implemented yet")
}

