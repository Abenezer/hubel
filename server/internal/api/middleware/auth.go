// Package middleware provides authentication and authorization middleware for the API.
package middleware

import (
	"context"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"

	"hubel/server/pkg/truauth"
)

// contextKey is a custom type for context keys to avoid collisions
type contextKey string

const userIdentityKey contextKey = "user_identity"

// AuthMiddleware creates authentication middleware using TruAuth
func AuthMiddleware(truAuthClient truauth.TruAuthClient) fiber.Handler {
	return func(c *fiber.Ctx) error {
		// Extract Authorization header (API key mode)
		authHeader := c.Get("Authorization")
		cookieHeader := c.Get("Cookie")

		// If no Authorization header is present, fall back to session-based auth
		if authHeader == "" {
			if cookieHeader == "" {
				log.Warn().Msg("Missing Authorization and Cookie headers")
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/unauthorized",
					"title":  "Unauthorized",
					"status": fiber.StatusUnauthorized,
					"detail": "Authorization or session cookie is required",
				})
			}

			// Session mode: delegate to TruAuth get-session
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

			identity := &truauth.UserIdentity{
				UserID:      session.TruAuthUserID,
				Email:       session.Email,
				Roles:       session.Roles,
				Permissions: session.Permissions,
			}

			ctx := context.WithValue(c.Context(), userIdentityKey, identity)
			c.SetUserContext(ctx)

			log.Info().
				Str("user_id", identity.UserID).
				Str("email", identity.Email).
				Strs("roles", identity.Roles).
				Msg("Session authentication successful")

			return c.Next()
		}

		// API key mode: parse Bearer token
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			log.Warn().Str("auth_header", authHeader[:min(20, len(authHeader))]).Msg("Invalid Authorization header format")
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/unauthorized",
				"title":  "Unauthorized",
				"status": fiber.StatusUnauthorized,
				"detail": "Authorization header must be in 'Bearer <token>' format",
			})
		}

		apiKey := parts[1]

		// Validate API key with TruAuth
		identity, err := truAuthClient.ValidateAPIKey(c.Context(), apiKey)
		if err != nil {
			log.Error().Err(err).Msg("TruAuth validation failed")

			switch err {
			case truauth.ErrInvalidAPIKey:
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/unauthorized",
					"title":  "Unauthorized",
					"status": fiber.StatusUnauthorized,
					"detail": "Invalid API key",
				})
			case truauth.ErrExpiredAPIKey:
				return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
					"type":   "https://hubel.dev/errors/unauthorized",
					"title":  "Unauthorized",
					"status": fiber.StatusUnauthorized,
					"detail": "API key has expired",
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
					"detail": "Authentication failed due to internal error",
				})
			}
		}

		// Store user identity in context
		ctx := context.WithValue(c.Context(), userIdentityKey, identity)
		c.SetUserContext(ctx)

		log.Info().
			Str("user_id", identity.UserID).
			Strs("roles", identity.Roles).
			Msg("Authentication successful")

		return c.Next()
	}
}

// GetUserIdentity extracts the user identity from the request context
func GetUserIdentity(c *fiber.Ctx) *truauth.UserIdentity {
	if identity, ok := c.UserContext().Value(userIdentityKey).(*truauth.UserIdentity); ok {
		return identity
	}
	return nil
}

// RequireAnyRole creates middleware that allows the request when the identity
// holds at least one of the given roles.
func RequireAnyRole(roles ...string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		identity := GetUserIdentity(c)
		if identity == nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/unauthorized",
				"title":  "Unauthorized",
				"status": fiber.StatusUnauthorized,
				"detail": "Authentication required",
			})
		}

		for _, userRole := range identity.Roles {
			for _, role := range roles {
				if userRole == role {
					return c.Next()
				}
			}
		}

		log.Warn().
			Str("user_id", identity.UserID).
			Strs("required_roles", roles).
			Strs("user_roles", identity.Roles).
			Msg("Insufficient permissions")

		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/forbidden",
			"title":  "Forbidden",
			"status": fiber.StatusForbidden,
			"detail": "Insufficient permissions",
		})
	}
}

// RequireRole creates middleware that requires a specific role.
func RequireRole(role string) fiber.Handler {
	return RequireAnyRole(role)
}

// RequirePermission creates middleware that requires a specific permission
func RequirePermission(permission string) fiber.Handler {
	return func(c *fiber.Ctx) error {
		identity := GetUserIdentity(c)
		if identity == nil {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/unauthorized",
				"title":  "Unauthorized",
				"status": fiber.StatusUnauthorized,
				"detail": "Authentication required",
			})
		}

		for _, userPerm := range identity.Permissions {
			if userPerm == permission {
				return c.Next()
			}
		}

		log.Warn().
			Str("user_id", identity.UserID).
			Str("required_permission", permission).
			Strs("user_permissions", identity.Permissions).
			Msg("Insufficient permissions")

		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/forbidden",
			"title":  "Forbidden",
			"status": fiber.StatusForbidden,
			"detail": "Insufficient permissions",
		})
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
