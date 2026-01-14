// Package api provides HTTP handlers and middleware for the business registry API.
package api

import (
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"

	"hubel/server/internal/business"
)

// ErrorHandler creates a centralized error handler for the API
func ErrorHandler(c *fiber.Ctx, err error) error {
	// Default error response
	response := ErrorResponse{
		Type:     "https://hubel.dev/errors/internal-server-error",
		Title:    "Internal Server Error",
		Status:   fiber.StatusInternalServerError,
		Detail:   "An unexpected error occurred",
		Instance: c.Path(),
	}

	// Handle known error types
	switch {
	case errors.Is(err, business.ErrNotFound):
		response.Type = "https://hubel.dev/errors/not-found"
		response.Title = "Not Found"
		response.Status = fiber.StatusNotFound
		response.Detail = "The requested resource was not found"

	case errors.Is(err, business.ErrImmutableField):
		response.Type = "https://hubel.dev/errors/unprocessable-entity"
		response.Title = "Unprocessable Entity"
		response.Status = fiber.StatusUnprocessableEntity
		response.Detail = "Field cannot be modified"

	case errors.Is(err, business.ErrDuplicateTIN):
		response.Type = "https://hubel.dev/errors/conflict"
		response.Title = "Conflict"
		response.Status = fiber.StatusConflict
		response.Detail = "TIN already exists"

	default:
		// Check if it's a validation error
		var validationErr business.ValidationErrors
		if errors.As(err, &validationErr) {
			fieldErrors := make([]FieldError, len(validationErr))
			for i, ve := range validationErr {
				fieldErrors[i] = FieldError{
					Field:   ve.Field,
					Message: ve.Message,
					Code:    ve.Code,
				}
			}

			validationResponse := NewValidationError("One or more fields are invalid", fieldErrors)
			validationResponse.Instance = c.Path()
			return c.Status(validationResponse.Status).JSON(validationResponse)
		}

		// Check if it's already an API error
		var apiErr *ErrorResponse
		if errors.As(err, &apiErr) {
			apiErr.Instance = c.Path()
			return c.Status(apiErr.Status).JSON(apiErr)
		}

		// Check if it's a Fiber error
		var fiberErr *fiber.Error
		if errors.As(err, &fiberErr) {
			response.Status = fiberErr.Code
			response.Title = http.StatusText(fiberErr.Code)
			response.Detail = fiberErr.Message
			response.Instance = c.Path()
			return c.Status(response.Status).JSON(response)
		}
	}

	// Log unexpected errors
	log.Error().
		Err(err).
		Str("path", c.Path()).
		Str("method", c.Method()).
		Str("ip", c.IP()).
		Msg("Unhandled error in request")

	return c.Status(response.Status).JSON(response)
}
