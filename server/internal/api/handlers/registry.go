package handlers

import (
	"net/http"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"

	"hubel/server/internal/ingest/sources/etrade"
)

// RegistryHandler serves admin-only registry observability: crawler status and
// the raw source payloads for one TIN.
type RegistryHandler struct {
	store etrade.Reader
}

func NewRegistryHandler(store etrade.Reader) *RegistryHandler {
	return &RegistryHandler{store: store}
}

// Status reports worker heartbeat, today's budget, probe totals, ranges, and
// recent failures.
func (h *RegistryHandler) Status(c *fiber.Ctx) error {
	status, err := h.store.Status(c.Context())
	if err != nil {
		log.Error().Err(err).Msg("Registry status failed")
		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to read registry status",
			Instance: c.Path(),
		})
	}
	return c.JSON(status)
}

// Source returns the stored registration and licence payloads for one TIN.
func (h *RegistryHandler) Source(c *fiber.Ctx) error {
	tin := strings.TrimSpace(c.Params("tin"))
	if err := validateTINFormat(tin); err != nil {
		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid TIN Format",
			Status:   http.StatusBadRequest,
			Detail:   err.Error(),
			Instance: c.Path(),
		})
	}

	records, err := h.store.SourceRecords(c.Context(), tin)
	if err != nil {
		log.Error().Str("tin", tin).Err(err).Msg("Registry source records failed")
		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to read registry source records",
			Instance: c.Path(),
		})
	}
	if records == nil {
		records = []etrade.SourceRecord{}
	}
	return c.JSON(fiber.Map{"data": records})
}
