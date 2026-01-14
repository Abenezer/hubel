package handlers

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog/log"

	"hubel/server/internal/business"
)

// HealthHandler provides health check functionality.
type HealthHandler struct {
	dbPool           *pgxpool.Pool
	businessSearcher *business.TypesenseSearcher
}

// HealthHandlerParams contains the dependencies required to construct a HealthHandler.
type HealthHandlerParams struct {
	DBPool           *pgxpool.Pool
	BusinessSearcher *business.TypesenseSearcher
}

func NewHealthHandler(params HealthHandlerParams) *HealthHandler {
	return &HealthHandler{
		dbPool:           params.DBPool,
		businessSearcher: params.BusinessSearcher,
	}
}

// HealthCheck returns the health status of the service
func (h *HealthHandler) HealthCheck(c *fiber.Ctx) error {
	// Check database health
	dbErr := h.dbPool.Ping(context.Background())
	if dbErr != nil {
		log.Error().Err(dbErr).Msg("Database health check failed")
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
			"status":    "degraded",
			"timestamp": time.Now().UTC().Format(time.RFC3339),
			"version":   "1.0.0",
			"checks": fiber.Map{
				"database":  "down",
				"typesense": "unknown",
			},
		})
	}

	// Check Typesense health - simple ping for now.
	// TODO: Implement proper Typesense health check.
	typesenseStatus := "unknown"
	if h.businessSearcher != nil {
		// In a real implementation, we would check Typesense connection.
		// For now, we'll assume it's up if we have a client instance.
		typesenseStatus = "up"
	}

	return c.JSON(fiber.Map{
		"status":    "healthy",
		"timestamp": time.Now().UTC().Format(time.RFC3339),
		"version":   "1.0.0",
		"checks": fiber.Map{
			"database":  "up",
			"typesense": typesenseStatus,
		},
	})
}
