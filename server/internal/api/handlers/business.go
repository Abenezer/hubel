package handlers

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/rs/zerolog/log"

	"hubel/server/internal/business"
)

// ErrorResponse represents an RFC 7807 Problem Details response
type ErrorResponse struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

// BusinessHandler handles business-related HTTP requests
type BusinessHandler struct {
	businessRepo business.BusinessRepository
}

// NewBusinessHandler creates a new BusinessHandler instance
func NewBusinessHandler(businessRepo business.BusinessRepository) *BusinessHandler {
	return &BusinessHandler{
		businessRepo: businessRepo,
	}
}

// GetByTIN handles GET requests for business lookup by TIN
// @Summary Get business by TIN
// @Description Retrieve business information by Tax Identification Number
// @Tags businesses
// @Accept json
// @Produce json
// @Param tin path string true "Tax Identification Number"
// @Success 200 {object} business.Business
// @Failure 400 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses/tin/{tin} [get]
func (h *BusinessHandler) GetByTIN(c *fiber.Ctx) error {
	// Extract TIN from URL parameter
	tin := c.Params("tin")
	
	// Log request received
	log.Info().
		Str("tin", tin).
		Str("path", c.Path()).
		Msg("TIN lookup request received")
	
	// Trim whitespace
	tin = strings.TrimSpace(tin)
	
	// Validate TIN format
	if err := validateTINFormat(tin); err != nil {
		log.Warn().
			Str("tin", tin).
			Str("error", err.Error()).
			Msg("TIN validation failed")
			
		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid TIN Format",
			Status:   http.StatusBadRequest,
			Detail:   err.Error(),
			Instance: c.Path(),
		})
	}
	
	log.Info().Str("tin", tin).Msg("TIN format validated successfully")
	
	// Query database for business by TIN
	log.Info().Str("tin", tin).Msg("Querying database for business")
	
	biz, err := h.businessRepo.GetByTIN(c.Context(), tin)
	if err != nil {
		if err == business.ErrNotFound {
			log.Warn().Str("tin", tin).Msg("Business not found")
			
			return c.Status(http.StatusNotFound).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/not-found",
				Title:    "Business Not Found",
				Status:   http.StatusNotFound,
				Detail:   "No business found with the provided TIN",
				Instance: c.Path(),
			})
		}
		
		log.Error().
			Str("tin", tin).
			Err(err).
			Msg("Database query failed")
			
		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to retrieve business information",
			Instance: c.Path(),
		})
	}
	
	log.Info().
		Str("tin", tin).
		Str("business_id", biz.ID.String()).
		Msg("Business found, returning response")
	
	// Return the business information wrapped in a data response
	return c.JSON(fiber.Map{
		"data": biz,
	})
}

// validateTINFormat validates the TIN format according to Ethiopian standards
// Ethiopian TIN format: 10 digits, no spaces or special characters
func validateTINFormat(tin string) error {
	// Check if empty
	if tin == "" {
		return &business.ValidationError{
			Field:   "tin",
			Message: "TIN is required",
			Code:    "REQUIRED",
		}
	}
	
	// Check length
	if len(tin) != 10 {
		return &business.ValidationError{
			Field:   "tin",
			Message: "TIN must be exactly 10 digits",
			Code:    "INVALID_FORMAT",
		}
	}
	
	// Check all characters are digits
	tinPattern := regexp.MustCompile(`^\d{10}$`)
	if !tinPattern.MatchString(tin) {
		return &business.ValidationError{
			Field:   "tin",
			Message: "TIN must contain only digits",
			Code:    "INVALID_FORMAT",
		}
	}
	
	return nil
}
