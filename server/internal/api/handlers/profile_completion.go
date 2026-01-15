package handlers

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"
)

// GetCompletion handles GET /businesses/{businessId}/profile/completion
func (h *ProfileHandler) GetCompletion(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("GetCompletion called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "profile completion endpoint not implemented yet")
}

