package api

import (
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/jackc/pgx/v5/pgxpool"

	"hubel/server/internal/api/handlers"
	"hubel/server/internal/api/middleware"
	"hubel/server/internal/business"
	"hubel/server/internal/ingest/sources/etrade"
	"hubel/server/internal/membership"
	"hubel/server/pkg/truauth"
)

// SetupRoutes configures all API routes for the Fiber application
func SetupRoutes(
	app *fiber.App,
	businessRepo business.BusinessRepository,
	businessSearch business.BusinessSearcher,
	truAuthClient truauth.TruAuthClient,
	healthHandler func(c *fiber.Ctx) error,
	dbPool *pgxpool.Pool,
	etradeReader handlers.TINReader,
	lookupWait time.Duration,
	workerTTL time.Duration,
	registryReader etrade.Reader,
	adminHandler *handlers.AdminHandler,
) {
	// Middleware setup
	app.Use(recover.New())
	app.Use(middleware.LoggingMiddleware())

	// API versioning prefix
	api := app.Group("/api/v1")

	// Health check endpoint (no auth required)
	api.Get("/health", healthHandler)

	// Initialize handlers
	handlerOptions := make([]handlers.Option, 0, 2)
	if etradeReader != nil {
		handlerOptions = append(handlerOptions,
			handlers.WithEtrade(etradeReader, lookupWait),
			handlers.WithWorkerTTL(workerTTL),
		)
	}
	businessHandler := handlers.NewBusinessHandler(businessRepo, businessSearch, handlerOptions...)

	// Initialize membership repositories
	claimsRepo := membership.NewPostgresClaimsRepository(dbPool)
	membershipsRepo := membership.NewPostgresMembershipsRepository(dbPool)

	// Initialize membership services
	claimService := membership.NewClaimService(claimsRepo, membershipsRepo)
	claimReviewService := membership.NewClaimReviewService(
		claimsRepo,
		membershipsRepo,
		membership.NewPostgresClaimApprover(dbPool),
	)

	claimsHandler := handlers.NewClaimsHandler(claimService, claimReviewService)
	profileHandler := handlers.NewProfileHandler()

	// Claim routes (authenticated)
	claims := api.Group("/claims")
	claims.Use(middleware.AuthMiddleware(truAuthClient))
	claims.Get("/me", claimsHandler.ListMyClaims)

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

	// Onboarding claim + profile endpoints (authenticated via dual-mode auth)
	onboardingGroup := businesses.Group("")
	onboardingGroup.Use(middleware.AuthMiddleware(truAuthClient))

	// Claim endpoints
	onboardingGroup.Post("/:businessId/claim", claimsHandler.RequestClaim)

	// Profile endpoints
	onboardingGroup.Get("/:businessId/profile", profileHandler.GetProfile)
	onboardingGroup.Patch("/:businessId/profile", profileHandler.PatchProfile)
	onboardingGroup.Get("/:businessId/profile/completion", profileHandler.GetCompletion)
	onboardingGroup.Post("/:businessId/profile/publish", profileHandler.PublishProfile)

	// Admin-only endpoints. Go remains the authorization authority; the admin
	// app only forwards the session cookie.
	admin := api.Group("/admin")
	admin.Use(middleware.AuthMiddleware(truAuthClient))
	// TruAuth organization managers are "owner" and "admin"; owner outranks admin.
	admin.Use(middleware.RequireAnyRole("owner", "admin"))
	admin.Post("/claims/:claimId/review", claimsHandler.ReviewClaim)
	if adminHandler != nil {
		adminHandler.Register(admin)
	}

	if registryReader != nil {
		registryHandler := handlers.NewRegistryHandler(registryReader)
		registryAdmin := admin.Group("/registry")
		registryAdmin.Use(middleware.AuthMiddleware(truAuthClient))
		registryAdmin.Use(middleware.RequireAnyRole("owner", "admin"))
		registryAdmin.Get("/status", registryHandler.Status)
		registryAdmin.Get("/tin/:tin/source", registryHandler.Source)
	}
}
