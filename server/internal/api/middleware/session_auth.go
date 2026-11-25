package middleware

import (
	"context"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"

	"hubel/server/pkg/truauth"
)

// SessionAuthMiddleware creates session-based authentication middleware using TruAuth
func SessionAuthMiddleware(truAuthClient truauth.TruAuthClient) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Get the Cookie header from the request
		cookieHeader := c.Get("Cookie")
		if cookieHeader == "" {
			log.Warn().Msg("Missing Cookie header for session auth")
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/unauthorized",
				"title":  "Unauthorized",
				"status": fiber.StatusUnauthorized,
				"detail": "Session authentication required",
			})
		}

		// Call TruAuth get-session endpoint
		session, err := truAuthClient.GetSession(c.Context(), cookieHeader)
		if err != nil {
			log.Error().Err(err).Msg("TruAuth session validation failed")

			switch err {
			case truauth.ErrInvalidSession:
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/unauthorized",
					"title":  "Unauthorized",
					"status": fiber.StatusUnauthorized,
					"detail": "Invalid session",
				})
			case truauth.ErrExpiredSession:
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/unauthorized",
					"title":  "Unauthorized",
					"status": fiber.StatusUnauthorized,
					"detail": "Session has expired",
				})
			case truauth.ErrNetworkError:
				return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/service-unavailable",
					"title":  "Service Unavailable",
					"status": fiber.StatusServiceUnavailable,
					"detail": "Authentication service temporarily unavailable",
				})
			default:
				return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/internal-server-error",
					"title":  "Internal Server Error",
					"status": fiber.StatusInternalServerError,
					"detail": "Session validation failed due to internal error",
				})
			}
		}

		// Create user identity from session
		identity := &truauth.UserIdentity{
			UserID:      session.TruAuthUserID,
			Email:       session.Email,
			Roles:       session.Roles,
			Permissions: session.Permissions,
		}

		// Store user identity in context
		ctx := context.WithValue(c.Context(), userIdentityKey, identity)
		c.SetUserContext(ctx)

		log.Info().
			Str("user_id", identity.UserID).
			Str("email", identity.Email).
			Strs("roles", identity.Roles).
			Msg("Session authentication successful")

		return c.Next()
	}
}
