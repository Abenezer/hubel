package middleware

import (
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
)

// LoggingMiddleware creates request logging middleware
func LoggingMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		start := time.Now()

		// Log incoming request
		log.Info().
			Str("method", c.Method()).
			Str("path", c.Path()).
			Str("query", string(c.Request().URI().QueryString())).
			Str("ip", c.IP()).
			Str("user_agent", c.Get("User-Agent")).
			Msg("Request started")

		// Process request
		err := c.Next()

		// Calculate duration
		duration := time.Since(start)

		// Log response
		statusCode := c.Response().StatusCode()
		logEvent := log.Info()

		// Use appropriate log level based on status code
		if statusCode >= 500 {
			logEvent = log.Error()
		} else if statusCode >= 400 {
			logEvent = log.Warn()
		}

		logEvent.
			Str("method", c.Method()).
			Str("path", c.Path()).
			Int("status", statusCode).
			Dur("duration", duration).
			Int("response_size", len(c.Response().Body())).
			Msg("Request completed")

		return err
	}
}

// RequestIDMiddleware adds a request ID to each request
func RequestIDMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		requestID := c.Get("X-Request-ID")
		if requestID == "" {
			requestID = generateRequestID()
		}

		// Add request ID to logger context
		logger := log.With().Str("request_id", requestID).Logger()
		c.Locals("logger", logger)

		// Set response header
		c.Set("X-Request-ID", requestID)

		return c.Next()
	}
}

// GetLogger retrieves the request-scoped logger
func GetLogger(c *fiber.Ctx) *zerolog.Logger {
	if logger, ok := c.Locals("logger").(*zerolog.Logger); ok {
		return logger
	}
	return &log.Logger
}

// generateRequestID generates a simple request ID
func generateRequestID() string {
	// In production, use a proper UUID or similar
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
