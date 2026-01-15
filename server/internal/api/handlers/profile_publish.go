package handlers

import (
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"
)

// PublishProfile handles POST /businesses/{businessId}/profile/publish
func (h *ProfileHandler) PublishProfile(c *fiber.Ctx) error {
	log.Info().Str("path", c.Path()).Msg("PublishProfile called (not implemented)")

	return fiber.NewError(http.StatusNotImplemented, "profile publish endpoint not implemented yet")
}

