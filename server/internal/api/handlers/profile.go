package handlers

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"
)

// ProfileHandler will handle profile GET/PATCH endpoints for onboarding.
//
// Phase 2 wires the routes and exposes Not Implemented stubs. Concrete
// implementations are added in later user-story phases.
type ProfileHandler struct{}

// NewProfileHandler creates a new ProfileHandler instance.
func NewProfileHandler() *ProfileHandler {
	return &ProfileHandler{}
}

// GetProfile handles GET /businesses/{businessId}/profile
func (h *ProfileHandler) GetProfile(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("GetProfile called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "profile endpoint not implemented yet")
}

// PatchProfile handles PATCH /businesses/{businessId}/profile
func (h *ProfileHandler) PatchProfile(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("PatchProfile called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "profile update endpoint not implemented yet")
}

