package api

import (
	"net/http"
)

// ErrorResponse represents an RFC 7807 Problem Details response
type ErrorResponse struct {
	Type   string `json:"type" example:"https://hubel.dev/errors/validation-error"`
	Title  string `json:"title" example:"Validation Failed"`
	Status int    `json:"status" example:"400"`
	Detail string `json:"detail,omitempty" example:"One or more fields are invalid"`
	// Instance is set by the error handler
	Instance string `json:"instance,omitempty" example:"/api/v1/businesses"`
}

func (e *ErrorResponse) Error() string {
	return e.Detail
}

// ValidationErrorResponse extends ErrorResponse for field-level validation errors
type ValidationErrorResponse struct {
	ErrorResponse
	Errors []FieldError `json:"errors,omitempty"`
}

func (e *ValidationErrorResponse) Error() string {
	return e.Detail
}

// FieldError represents a field-level validation error
type FieldError struct {
	Field   string `json:"field" example:"tin"`
	Message string `json:"message" example:"TIN must be exactly 10 digits"`
	Code    string `json:"code" example:"INVALID_FORMAT"`
}


// NewError creates a new ErrorResponse
func NewError(status int, title, detail string) *ErrorResponse {
	return &ErrorResponse{
		Type:   getErrorType(status),
		Title:  title,
		Status: status,
		Detail: detail,
	}
}

// NewValidationError creates a new ValidationErrorResponse
func NewValidationError(detail string, fieldErrors []FieldError) *ValidationErrorResponse {
	return &ValidationErrorResponse{
		ErrorResponse: ErrorResponse{
			Type:   "https://hubel.dev/errors/validation-error",
			Title:  "Validation Failed",
			Status: http.StatusBadRequest,
			Detail: detail,
		},
		Errors: fieldErrors,
	}
}

// getErrorType returns the appropriate error type URI for a status code
func getErrorType(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "https://hubel.dev/errors/bad-request"
	case http.StatusUnauthorized:
		return "https://hubel.dev/errors/unauthorized"
	case http.StatusForbidden:
		return "https://hubel.dev/errors/forbidden"
	case http.StatusNotFound:
		return "https://hubel.dev/errors/not-found"
	case http.StatusConflict:
		return "https://hubel.dev/errors/conflict"
	case http.StatusUnprocessableEntity:
		return "https://hubel.dev/errors/unprocessable-entity"
	case http.StatusTooManyRequests:
		return "https://hubel.dev/errors/too-many-requests"
	case http.StatusInternalServerError:
		return "https://hubel.dev/errors/internal-server-error"
	case http.StatusNotImplemented:
		return "https://hubel.dev/errors/not-implemented"
	case http.StatusBadGateway:
		return "https://hubel.dev/errors/bad-gateway"
	case http.StatusServiceUnavailable:
		return "https://hubel.dev/errors/service-unavailable"
	case http.StatusGatewayTimeout:
		return "https://hubel.dev/errors/gateway-timeout"
	default:
		return "https://hubel.dev/errors/internal-server-error"
	}
}