package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/typesense/typesense-go/typesense"

	"hubel/server/internal/admin"
	"hubel/server/internal/api"
	"hubel/server/internal/api/handlers"
	"hubel/server/internal/business"
	"hubel/server/internal/config"
	"hubel/server/internal/database"
	"hubel/server/internal/ingest/sources/etrade"
	ingeststore "hubel/server/internal/ingest/store"
	"hubel/server/pkg/truauth"
)

func main() {
	// Initialize logger
	logger := zerolog.New(os.Stdout).With().Timestamp().Logger()
	log.Logger = logger

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to load configuration")
	}

	log.Info().Msg("Starting Hubel Business Registry API")
	log.Info().Interface("config", cfg).Msg("Loaded configuration")

	// Initialize database connection
	dbPool, err := database.NewDatabase(cfg.DatabaseURL, database.Config{
		MaxOpenConns:    cfg.MaxOpenConns,
		MaxIdleConns:    cfg.MaxIdleConns,
		ConnMaxLifetime: cfg.ConnMaxLifetime,
	})
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to connect to database")
	}
	defer dbPool.Close()

	log.Info().Msg("Database connection established")

	// Run database migrations
	if err := database.RunMigrations(dbPool); err != nil {
		dbPool.Close()
		log.Fatal().Err(err).Msg("Failed to run database migrations")
	}

	log.Info().Msg("Database migrations completed")

	// Initialize repositories
	businessRepo := business.NewPostgresRepository(dbPool)

	// Initialize Typesense searcher
	businessSearcher := business.NewTypesenseSearcher(
		typesense.NewClient(
			typesense.WithServer(cfg.TypesenseURL),
			typesense.WithAPIKey(cfg.TypesenseAPIKey),
		),
		"businesses", // collection name
	)

	// Initialize TruAuth client
	truAuthClient := truauth.NewClient(cfg.TruAuthURL, cfg.TruAuthCacheTTL)

	// Create Fiber app
	app := fiber.New(fiber.Config{
		AppName:               "Hubel Business Registry",
		ReadTimeout:           cfg.ReadTimeout,
		WriteTimeout:          cfg.WriteTimeout,
		DisableStartupMessage: true,
		ErrorHandler:          api.ErrorHandler,
	})

	// Health check handler
	healthHandler := func(c *fiber.Ctx) error {
		// Check database health
		dbErr := dbPool.Ping(context.Background())
		if dbErr != nil {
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

		// Check Typesense health - simple ping for now
		// TODO: Implement proper Typesense health check
		typesenseStatus := "up"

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

	// Setup routes. The API reads the registry cache from Postgres only; the
	// crawler owns portal traffic.
	sharedStore := ingeststore.New(dbPool)
	etradeReader := etrade.NewPostgresStore(dbPool, sharedStore)
	etradeReader.SetBaseURL(cfg.EtradeBaseURL)
	etradeReader.SetDailyBudget(cfg.EtradeDailyRequestBudget)
	adminStore := admin.NewStore(dbPool)
	adminHandler := handlers.NewAdminHandler(adminStore, sharedStore, etradeReader, cfg.AdminQueryTimeout, cfg.EtradeMaxRangeWidth)
	api.SetupRoutes(app, businessRepo, businessSearcher, truAuthClient, healthHandler, dbPool, etradeReader, cfg.LookupWait, cfg.EtradeHeartbeatTTL, etradeReader, adminHandler)

	// Start server
	go func() {
		if err := app.Listen(":" + fmt.Sprintf("%d", cfg.Port)); err != nil {
			log.Fatal().Err(err).Msg("Server failed to start")
		}
	}()

	log.Info().Int("port", cfg.Port).Msg("Server listening")

	// Graceful shutdown
	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, syscall.SIGINT, syscall.SIGTERM)
	<-shutdown

	log.Info().Msg("Shutting down server...")

	// Shutdown Fiber app
	if err := app.Shutdown(); err != nil {
		log.Error().Err(err).Msg("Error during server shutdown")
	}

	log.Info().Msg("Server shutdown complete")
}
