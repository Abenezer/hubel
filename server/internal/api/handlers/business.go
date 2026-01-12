package handlers

import (
	"net/http"
	"regexp"
	"strconv"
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
	businessRepo   business.BusinessRepository
	businessSearch business.BusinessSearcher
}

// NewBusinessHandler creates a new BusinessHandler instance
func NewBusinessHandler(businessRepo business.BusinessRepository, businessSearch business.BusinessSearcher) *BusinessHandler {
	return &BusinessHandler{
		businessRepo:   businessRepo,
		businessSearch: businessSearch,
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

// SearchByName handles GET requests for business search by name
// @Summary Search businesses by name
// @Description Perform fuzzy name-based search for businesses
// @Tags businesses
// @Accept json
// @Produce json
// @Param q query string true "Search query (business name or partial name)"
// @Param limit query int false "Maximum number of results to return" default(50)
// @Success 200 {object} BusinessSearchResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses/search [get]
func (h *BusinessHandler) SearchByName(c *fiber.Ctx) error {
	// Extract query parameters
	query := c.Query("q")
	limitStr := c.Query("limit", "50")

	// Log request received
	log.Info().
		Str("query", query).
		Str("limit", limitStr).
		Str("path", c.Path()).
		Msg("Business search request received")

	// Validate query parameter
	if err := validateSearchQuery(query); err != nil {
		log.Warn().
			Str("query", query).
			Str("error", err.Error()).
			Msg("Search query validation failed")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Search Parameters",
			Status:   http.StatusBadRequest,
			Detail:   err.Error(),
			Instance: c.Path(),
		})
	}

	// Parse and validate limit parameter
	limit, err := validateSearchLimit(limitStr)
	if err != nil {
		log.Warn().
			Str("limit", limitStr).
			Str("error", err.Error()).
			Msg("Search limit validation failed")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Search Parameters",
			Status:   http.StatusBadRequest,
			Detail:   err.Error(),
			Instance: c.Path(),
		})
	}

	log.Info().
		Str("query", query).
		Int("limit", limit).
		Msg("Search parameters validated successfully")

	// Perform search
	log.Info().
		Str("query", query).
		Int("limit", limit).
		Msg("Performing business search")

	results, err := h.businessSearch.SearchByName(c.Context(), query, limit)
	if err != nil {
		log.Error().
			Str("query", query).
			Int("limit", limit).
			Err(err).
			Msg("Search operation failed")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to perform business search",
			Instance: c.Path(),
		})
	}

	log.Info().
		Str("query", query).
		Int("result_count", len(results)).
		Msg("Search completed successfully")

	// Return search results
	return c.JSON(fiber.Map{
		"data":   results,
		"query":  query,
		"count":  len(results),
	})
}

// validateSearchQuery validates the search query parameter
func validateSearchQuery(query string) error {
	// Check if empty
	if query == "" {
		return &business.ValidationError{
			Field:   "q",
			Message: "Search query is required",
			Code:    "REQUIRED",
		}
	}

	// Trim whitespace
	query = strings.TrimSpace(query)

	// Check minimum length
	if len(query) < 3 {
		return &business.ValidationError{
			Field:   "q",
			Message: "Search query must be at least 3 characters long",
			Code:    "TOO_SHORT",
		}
	}

	// Check maximum length (reasonable limit)
	if len(query) > 100 {
		return &business.ValidationError{
			Field:   "q",
			Message: "Search query must be at most 100 characters long",
			Code:    "TOO_LONG",
		}
	}

	return nil
}

// validateSearchLimit validates and parses the limit parameter
func validateSearchLimit(limitStr string) (int, error) {
	// Parse the limit
	limit := 50 // default
	if limitStr != "" {
		// Use strconv for proper parsing
		parsedLimit, err := strconv.Atoi(limitStr)
		if err != nil {
			return 0, &business.ValidationError{
				Field:   "limit",
				Message: "Limit must be a valid integer",
				Code:    "INVALID_FORMAT",
			}
		}

		// Validate range
		if parsedLimit < 1 || parsedLimit > 100 {
			return 0, &business.ValidationError{
				Field:   "limit",
				Message: "Limit must be between 1 and 100",
				Code:    "INVALID_VALUE",
			}
		}

		limit = parsedLimit
	}

	return limit, nil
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
