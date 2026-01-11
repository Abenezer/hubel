package api

import (
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/api/middleware"
	"hubel/server/internal/business"
	"hubel/server/pkg/truauth"
)

// SetupRoutes configures all API routes for the Fiber application
func SetupRoutes(
	app *fiber.App,
	businessRepo business.BusinessRepository,
	truAuthClient truauth.TruAuthClient,
	healthHandler func(c *fiber.Ctx) error,
) {
	// Middleware setup
	app.Use(recover.New())
	app.Use(middleware.LoggingMiddleware())

	// API versioning prefix
	api := app.Group("/api/v1")

	// Health check endpoint (no auth required)
	api.Get("/health", healthHandler)

	// Initialize handlers
	businessHandler := handlers.NewBusinessHandler(businessRepo)

	// Business routes
	businesses := api.Group("/businesses")

	// Public read-only endpoints
	businesses.Get("/tin/:tin", businessHandler.GetByTIN)

	businesses.Get("/search", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Business search not yet implemented",
		})
	})

	businesses.Get("/:id", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Business lookup by ID not yet implemented",
		})
	})

	businesses.Get("/", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Business listing not yet implemented",
		})
	})

	// Authenticated endpoints (require TruAuth API key)
	authGroup := businesses.Group("")
	authGroup.Use(middleware.AuthMiddleware(truAuthClient))

	authGroup.Post("/", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Business creation not yet implemented",
		})
	})

	authGroup.Put("/:id", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Business update not yet implemented",
		})
	})

	authGroup.Delete("/:id", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Business deletion not yet implemented",
		})
	})

	authGroup.Post("/bulk-import", func(c *fiber.Ctx) error {
		return c.Status(fiber.StatusNotImplemented).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/not-implemented",
			"title":  "Not Implemented",
			"status": fiber.StatusNotImplemented,
			"detail": "Bulk import not yet implemented",
		})
	})
}