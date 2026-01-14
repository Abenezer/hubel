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
	businessSearch business.BusinessSearcher,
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
	businessHandler := handlers.NewBusinessHandler(businessRepo, businessSearch)

	// Business routes
	businesses := api.Group("/businesses")

	// Public read-only endpoints
	businesses.Get("/tin/:tin", businessHandler.GetByTIN)

	businesses.Get("/search", businessHandler.SearchByName)

	businesses.Get("/:id", businessHandler.GetByID)

	businesses.Get("/", businessHandler.ListBusinesses)

	// Authenticated endpoints (require TruAuth API key)
	authGroup := businesses.Group("")
	authGroup.Use(middleware.AuthMiddleware(truAuthClient))

	authGroup.Post("/", businessHandler.CreateBusiness)

	authGroup.Put("/:id", businessHandler.UpdateBusiness)

	authGroup.Delete("/:id", businessHandler.DeleteBusiness)

	authGroup.Post("/bulk-import", businessHandler.BulkImportBusinesses)
}
