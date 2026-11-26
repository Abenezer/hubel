// Package handlers contains HTTP handlers for the Business Registry API.
package handlers

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"hubel/server/internal/business"
)

// ErrorResponse represents an RFC 7807 Problem Details response.
type ErrorResponse struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
}

// CreateBusinessRequest represents the request body for creating a new business.
type CreateBusinessRequest struct {
	TIN               string  `json:"tin" validate:"required,len=10,numeric"`
	RegisteredName    string  `json:"registered_name" validate:"required,max=255"`
	TradeName         *string `json:"trade_name,omitempty" validate:"omitempty,max=255"`
	BusinessType      string  `json:"business_type" validate:"required,oneof=sole_proprietorship private_limited_company public_limited_company partnership cooperative"` //nolint:lll // validation options need to remain in a single tag
	OperationalStatus string  `json:"operational_status" validate:"required,oneof=active inactive suspended dissolved"`                                                   //nolint:lll // validation options need to remain in a single tag
	RegistrationDate  string  `json:"registration_date" validate:"required,datetime=2006-01-02"`
	Address           string  `json:"address" validate:"required,max=2000"`
	ContactPhone      *string `json:"contact_phone,omitempty" validate:"omitempty,e164"`
	ContactEmail      *string `json:"contact_email,omitempty" validate:"omitempty,email"`
}

// UpdateBusinessRequest represents the request body for updating an existing business.
type UpdateBusinessRequest struct {
	TIN               *string `json:"tin,omitempty" validate:"omitempty,len=10,numeric"`
	RegisteredName    string  `json:"registered_name" validate:"required,max=255"`
	TradeName         *string `json:"trade_name,omitempty" validate:"omitempty,max=255"`
	BusinessType      string  `json:"business_type" validate:"required,oneof=sole_proprietorship private_limited_company public_limited_company partnership cooperative"` //nolint:lll // validation options need to remain in a single tag
	OperationalStatus string  `json:"operational_status" validate:"required,oneof=active inactive suspended dissolved"`                                                   //nolint:lll // validation options need to remain in a single tag
	RegistrationDate  string  `json:"registration_date" validate:"required,datetime=2006-01-02"`
	Address           string  `json:"address" validate:"required,max=2000"`
	ContactPhone      *string `json:"contact_phone,omitempty" validate:"omitempty,e164"`
	ContactEmail      *string `json:"contact_email,omitempty" validate:"omitempty,email"`
	UpdatedAt         *string `json:"updated_at,omitempty" validate:"omitempty,datetime=2006-01-02T15:04:05Z07:00"` //nolint:lll // validation format needs to remain in a single tag
}

// TINReader is the registry surface the TIN lookup needs. It is declared here
// so the API does not import the crawler source package.
type TINReader interface {
	GetDetail(ctx context.Context, tin string) (*business.Detail, error)
	GetProbe(ctx context.Context, tin string) (*business.RegistryProbe, error)
	EnqueueFetch(ctx context.Context, tin string) (bool, error)
	WorkerHealthy(ctx context.Context, ttl time.Duration) (bool, error)
}

// Option configures optional business-handler behavior.
type Option func(*BusinessHandler)

// WithEtrade enables the registry cache path. Without it the handler keeps the
// pre-registry response shape exactly.
func WithEtrade(reader TINReader, wait time.Duration) Option {
	return func(h *BusinessHandler) {
		h.etrade = reader
		h.lookupWait = wait
	}
}

// WithWorkerTTL overrides how stale a heartbeat may be before cache-through
// treats the worker as unavailable.
func WithWorkerTTL(ttl time.Duration) Option {
	return func(h *BusinessHandler) {
		if ttl > 0 {
			h.workerTTL = ttl
		}
	}
}

// LookupMeta describes how a TIN lookup was served.
type LookupMeta struct {
	Cache                 string     `json:"cache"`
	Source                string     `json:"source,omitempty"`
	SyncedAt              *time.Time `json:"synced_at,omitempty"`
	FetchQueued           bool       `json:"fetch_queued,omitempty"`
	NextAttemptAt         *time.Time `json:"next_attempt_at,omitempty"`
	MissingLicenseDetails bool       `json:"missing_license_details,omitempty"`
}

// BusinessHandler handles business-related HTTP requests
type BusinessHandler struct {
	businessRepo   business.BusinessRepository
	businessSearch business.BusinessSearcher
	validator      *validator.Validate
	etrade         TINReader
	lookupWait     time.Duration
	workerTTL      time.Duration
}

// NewBusinessHandler creates a new BusinessHandler instance
func NewBusinessHandler(businessRepo business.BusinessRepository, businessSearch business.BusinessSearcher, opts ...Option) *BusinessHandler {
	validate := validator.New()

	// Configure validator to use JSON field names for error messages
	validate.RegisterTagNameFunc(func(fld reflect.StructField) string {
		name := strings.SplitN(fld.Tag.Get("json"), ",", 2)[0]
		if name == "-" {
			return ""
		}
		return name
	})

	// Register custom validation for business types and operational statuses
	if err := validate.RegisterValidation("business_type", func(fl validator.FieldLevel) bool {
		businessType := fl.Field().String()
		return businessType == "sole_proprietorship" ||
			businessType == "private_limited_company" ||
			businessType == "public_limited_company" ||
			businessType == "partnership" ||
			businessType == "cooperative"
	}); err != nil {
		log.Error().Err(err).Msg("failed to register business_type validator")
	}

	if err := validate.RegisterValidation("operational_status", func(fl validator.FieldLevel) bool {
		status := fl.Field().String()
		return status == "active" ||
			status == "inactive" ||
			status == "suspended" ||
			status == "dissolved"
	}); err != nil {
		log.Error().Err(err).Msg("failed to register operational_status validator")
	}

	handler := &BusinessHandler{
		businessRepo:   businessRepo,
		businessSearch: businessSearch,
		validator:      validate,
		workerTTL:      2 * time.Minute,
	}
	for _, opt := range opts {
		opt(handler)
	}
	return handler
}

// GetByID handles GET requests for business lookup by internal UUID
// @Summary Get business by ID
// @Description Retrieve business information by internal UUID
// @Tags businesses
// @Accept json
// @Produce json
// @Param id path string true "Business UUID"
// @Success 200 {object} business.Business
// @Failure 400 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses/{id} [get]
func (h *BusinessHandler) GetByID(c *fiber.Ctx) error {
	// Extract business ID from URL parameter
	businessIDStr := c.Params("id")

	// Log request received
	log.Info().
		Str("business_id", businessIDStr).
		Str("path", c.Path()).
		Msg("Business ID lookup request received")

	// Parse UUID
	businessID, err := uuid.Parse(businessIDStr)
	if err != nil {
		log.Warn().
			Str("business_id", businessIDStr).
			Str("error", err.Error()).
			Msg("Invalid business ID format")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Business ID",
			Status:   http.StatusBadRequest,
			Detail:   "Business ID must be a valid UUID",
			Instance: c.Path(),
		})
	}

	log.Info().Str("business_id", businessID.String()).Msg("Business ID format validated successfully")

	// Query database for business by ID
	log.Info().Str("business_id", businessID.String()).Msg("Querying database for business")

	biz, err := h.businessRepo.GetByID(c.Context(), businessID)
	if err != nil {
		if err == business.ErrNotFound {
			log.Warn().Str("business_id", businessID.String()).Msg("Business not found")

			return c.Status(http.StatusNotFound).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/not-found",
				Title:    "Business Not Found",
				Status:   http.StatusNotFound,
				Detail:   "No business found with the provided ID",
				Instance: c.Path(),
			})
		}

		log.Error().
			Str("business_id", businessID.String()).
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
		Str("business_id", businessID.String()).
		Str("tin", tinValue(biz.TIN)).
		Msg("Business found, returning response")

	// Return the business information wrapped in a data response
	return c.JSON(fiber.Map{
		"data": biz,
	})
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

	// Cache-first: the registry detail carries licences and managers.
	if h.etrade != nil {
		detail, err := h.etrade.GetDetail(c.Context(), tin)
		if err != nil && !errors.Is(err, business.ErrNotFound) {
			log.Error().Str("tin", tin).Err(err).Msg("Registry lookup failed")
			return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/internal-server-error",
				Title:    "Internal Server Error",
				Status:   http.StatusInternalServerError,
				Detail:   "Failed to retrieve business information",
				Instance: c.Path(),
			})
		}
		if detail != nil {
			return h.registryHit(c, tin, detail)
		}
		return h.registryMiss(c, tin)
	}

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

// registryHit returns the canonical business plus the lookup metadata.
func (h *BusinessHandler) registryHit(c *fiber.Ctx, tin string, detail *business.Detail) error {
	meta := LookupMeta{Cache: "hit", Source: detail.DataSource, SyncedAt: detail.SourceSyncedAt}
	if probe, err := h.etrade.GetProbe(c.Context(), tin); err == nil && probe != nil && probe.Status == "partial" {
		meta.Cache = "partial"
		meta.MissingLicenseDetails = true
		meta.NextAttemptAt = probe.NextAttemptAt
	}
	return c.JSON(fiber.Map{"data": detail, "meta": meta})
}

// registryMiss implements the cache-through policy: the default path stays
// 404 (queueing when the worker is healthy), while ?wait=true polls briefly.
func (h *BusinessHandler) registryMiss(c *fiber.Ctx, tin string) error {
	ctx := c.Context()
	now := time.Now().UTC()

	probe, err := h.etrade.GetProbe(ctx, tin)
	if err != nil {
		log.Warn().Str("tin", tin).Err(err).Msg("Registry probe lookup failed")
		probe = nil
	}
	healthy, err := h.etrade.WorkerHealthy(ctx, h.workerTTL)
	if err != nil {
		log.Warn().Str("tin", tin).Err(err).Msg("Registry worker health check failed")
		healthy = false
	}

	// A probe that is not due yet is authoritative: do not hammer the portal
	// from repeated lookups, and do not claim a queue that will not run.
	fresh := probe != nil && probe.NextAttemptAt != nil && probe.NextAttemptAt.After(now)

	if probe != nil && probe.Status == "absent" && fresh {
		return h.registryMissResponse(c, http.StatusNotFound, "absent", false, probe)
	}

	if c.QueryBool("wait") && probe != nil &&
		(probe.Status == "failed" || probe.Status == "skipped") &&
		probe.NextAttemptAt != nil && probe.NextAttemptAt.After(now) {
		return h.registryMissResponse(c, http.StatusUnprocessableEntity, "miss", false, probe)
	}

	if c.QueryBool("wait") && !healthy {
		c.Set("Retry-After", "2")
		return c.Status(http.StatusServiceUnavailable).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/service-unavailable",
			Title:    "Registry Unavailable",
			Status:   http.StatusServiceUnavailable,
			Detail:   "The registry worker is not available; retry later",
			Instance: c.Path(),
		})
	}

	queued := false
	if healthy && !fresh {
		if added, err := h.etrade.EnqueueFetch(ctx, tin); err != nil {
			log.Warn().Str("tin", tin).Err(err).Msg("Registry fetch enqueue failed")
		} else {
			queued = added
		}
	}

	if !c.QueryBool("wait") {
		return h.registryMissResponse(c, http.StatusNotFound, "miss", queued, probe)
	}
	return h.waitForRegistry(c, tin)
}

func (h *BusinessHandler) registryMissResponse(c *fiber.Ctx, status int, cache string, queued bool, probe *business.RegistryProbe) error {
	meta := LookupMeta{Cache: cache, FetchQueued: queued}
	if probe != nil {
		meta.NextAttemptAt = probe.NextAttemptAt
	}

	response := ErrorResponse{
		Type:     "https://hubel.dev/errors/not-found",
		Title:    "Business Not Found",
		Status:   status,
		Detail:   "No business found with the provided TIN",
		Instance: c.Path(),
	}
	if status == http.StatusUnprocessableEntity {
		response.Type = "https://hubel.dev/errors/unprocessable-entity"
		response.Title = "Registry Fetch Failed"
		response.Detail = "The registry could not fetch this TIN; retry after next_attempt_at"
	}

	return c.Status(status).JSON(fiber.Map{
		"type":     response.Type,
		"title":    response.Title,
		"status":   response.Status,
		"detail":   response.Detail,
		"instance": response.Instance,
		"meta":     meta,
	})
}

// waitForRegistry polls Postgres, never the portal, for up to the configured
// wait budget.
func (h *BusinessHandler) waitForRegistry(c *fiber.Ctx, tin string) error {
	wait := h.lookupWait
	if wait <= 0 {
		wait = 3 * time.Second
	}

	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-c.Context().Done():
			return c.Context().Err()
		case <-deadline.C:
			c.Set("Retry-After", "2")
			return c.Status(http.StatusAccepted).JSON(fiber.Map{
				"status":              "fetching",
				"tin":                 tin,
				"retry_after_seconds": 2,
			})
		case <-ticker.C:
			// A worker may fail the fetch while we wait; report it instead of
			// burning the whole budget and returning 202.
			if probe, err := h.etrade.GetProbe(c.Context(), tin); err == nil && probe != nil &&
				(probe.Status == "failed" || probe.Status == "skipped") &&
				probe.NextAttemptAt != nil && probe.NextAttemptAt.After(time.Now().UTC()) {
				return h.registryMissResponse(c, http.StatusUnprocessableEntity, "miss", false, probe)
			}

			detail, err := h.etrade.GetDetail(c.Context(), tin)
			if err != nil && !errors.Is(err, business.ErrNotFound) {
				log.Error().Str("tin", tin).Err(err).Msg("Registry poll failed")
				return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
					Type:     "https://hubel.dev/errors/internal-server-error",
					Title:    "Internal Server Error",
					Status:   http.StatusInternalServerError,
					Detail:   "Failed to retrieve business information",
					Instance: c.Path(),
				})
			}
			if detail != nil {
				return h.registryHit(c, tin, detail)
			}
		}
	}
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
		"data":  results,
		"query": query,
		"count": len(results),
	})
}

// ListBusinesses handles GET requests for listing businesses with pagination
// @Summary List businesses
// @Description Retrieve paginated list of businesses with optional filtering
// @Tags businesses
// @Accept json
// @Produce json
// @Param offset query int false "Number of records to skip" default(0)
// @Param limit query int false "Maximum number of records to return" default(50)
// @Param operational_status query string false "Filter by operational status"
// @Success 200 {object} BusinessListResponse
// @Failure 400 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses [get]
func (h *BusinessHandler) ListBusinesses(c *fiber.Ctx) error {
	// Extract query parameters
	offsetStr := c.Query("offset", "0")
	limitStr := c.Query("limit", "50")
	operationalStatusStr := c.Query("operational_status")

	// Log request received
	log.Info().
		Str("offset", offsetStr).
		Str("limit", limitStr).
		Str("operational_status", operationalStatusStr).
		Str("path", c.Path()).
		Msg("Business list request received")

	// Parse and validate offset parameter
	offset, err := strconv.Atoi(offsetStr)
	if err != nil || offset < 0 {
		logEvent := log.Warn().
			Str("offset", offsetStr)
		if err != nil {
			logEvent = logEvent.Str("error", err.Error())
		}
		if offset < 0 {
			logEvent = logEvent.Str("reason", "offset must be non-negative")
		}
		logEvent.Msg("Invalid offset parameter")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/validation-failed",
			Title:    "Validation Failed",
			Status:   http.StatusBadRequest,
			Detail:   "Offset must be a non-negative integer",
			Instance: c.Path(),
		})
	}

	// Parse and validate limit parameter
	limit, err := strconv.Atoi(limitStr)
	if err != nil || limit < 1 || limit > 100 {
		logEvent := log.Warn().
			Str("limit", limitStr)
		if err != nil {
			logEvent = logEvent.Str("error", err.Error())
		}
		if limit < 1 || limit > 100 {
			logEvent = logEvent.Str("reason", "limit must be between 1 and 100")
		}
		logEvent.Msg("Invalid limit parameter")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/validation-failed",
			Title:    "Validation Failed",
			Status:   http.StatusBadRequest,
			Detail:   "Limit must be an integer between 1 and 100",
			Instance: c.Path(),
		})
	}

	// Parse and validate operational_status parameter
	var operationalStatus *business.OperationalStatus
	if operationalStatusStr != "" {
		status := business.OperationalStatus(operationalStatusStr)
		if !isValidOperationalStatus(status) {
			log.Warn().
				Str("operational_status", operationalStatusStr).
				Msg("Invalid operational status parameter")

			return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/validation-failed",
				Title:    "Validation Failed",
				Status:   http.StatusBadRequest,
				Detail:   "Operational status must be one of: active, inactive, suspended, closed",
				Instance: c.Path(),
			})
		}
		operationalStatus = &status
	}

	log.Info().
		Int("offset", offset).
		Int("limit", limit).
		Interface("operational_status", operationalStatus).
		Msg("List parameters validated successfully")

	// Create list options
	opts := business.ListOptions{
		Offset:            offset,
		Limit:             limit,
		OperationalStatus: operationalStatus,
		IncludeDeleted:    false, // Don't include soft-deleted businesses in list
	}

	// Query database for businesses
	log.Info().
		Int("offset", offset).
		Int("limit", limit).
		Msg("Querying database for business list")

	businesses, total, err := h.businessRepo.List(c.Context(), opts)
	if err != nil {
		log.Error().
			Int("offset", offset).
			Int("limit", limit).
			Err(err).
			Msg("Database query failed")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to retrieve business list",
			Instance: c.Path(),
		})
	}

	log.Info().
		Int("result_count", len(businesses)).
		Int64("total_count", total).
		Msg("Business list query completed successfully")

	// Return the business list wrapped in a response
	return c.JSON(fiber.Map{
		"data":   businesses,
		"total":  total,
		"offset": offset,
		"limit":  limit,
	})
}

// CreateBusiness handles POST requests for creating new businesses
// @Summary Create a new business
// @Description Register a new business with complete official information
// @Tags businesses
// @Accept json
// @Produce json
// @Param business body CreateBusinessRequest true "Business registration data"
// @Success 201 {object} business.Business
// @Failure 400 {object} ErrorResponse
// @Failure 409 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses [post]
func (h *BusinessHandler) CreateBusiness(c *fiber.Ctx) error {
	// Log request received
	log.Info().Msg("Business creation request received")

	// Parse request body
	var request CreateBusinessRequest
	if parseErr := c.BodyParser(&request); parseErr != nil {
		log.Warn().Err(parseErr).Msg("Failed to parse request body")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Request Body",
			Status:   http.StatusBadRequest,
			Detail:   "Failed to parse JSON request body",
			Instance: c.Path(),
		})
	}

	log.Info().Interface("request", request).Msg("Request body parsed successfully")

	// Validate request fields
	if validationErrors := validateCreateBusinessRequest(&request, h.validator); len(validationErrors) > 0 {
		log.Warn().Int("error_count", len(validationErrors)).Msg("Validation failed")

		// Build field-level error response
		fieldErrors := make(map[string]string)
		for _, ve := range validationErrors {
			fieldErrors[ve.Field] = ve.Message
		}

		// Check if contact validation failed specifically
		detailMsg := "validation failed for one or more fields"
		if _, hasContactError := fieldErrors["contact"]; hasContactError {
			detailMsg = "validation failed: at least one contact method is required"
		}

		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/validation-failed",
			"title":  "Validation Failed",
			"status": http.StatusBadRequest,
			"detail": detailMsg,
			"errors": fieldErrors,
		})
	}

	log.Info().Msg("Request validation passed")

	// Convert request to business model
	businessModel, err := requestToBusinessModel(&request)
	if err != nil {
		log.Error().Err(err).Msg("Failed to convert request to business model")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to process business registration",
			Instance: c.Path(),
		})
	}

	// Normalize business data
	business.NormalizeBusiness(businessModel)

	// Check for duplicate TIN
	log.Info().Str("tin", tinValue(businessModel.TIN)).Msg("Checking for duplicate TIN")

	existingBusiness, err := h.businessRepo.GetByTIN(c.Context(), tinValue(businessModel.TIN))
	if err == nil && existingBusiness != nil {
		log.Warn().Str("tin", tinValue(businessModel.TIN)).Msg("Duplicate TIN detected")

		return c.Status(http.StatusConflict).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/conflict",
			Title:    "Business Already Exists",
			Status:   http.StatusConflict,
			Detail:   "A business with this TIN already exists",
			Instance: c.Path(),
		})
	}
	if err != nil && err != business.ErrNotFound {
		log.Error().Err(err).Str("tin", tinValue(businessModel.TIN)).Msg("Error checking for duplicate TIN")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to check for duplicate TIN",
			Instance: c.Path(),
		})
	}

	log.Info().Str("tin", tinValue(businessModel.TIN)).Msg("TIN uniqueness verified")

	// Create business in database
	log.Info().Str("tin", tinValue(businessModel.TIN)).Msg("Creating business in database")

	if err := h.businessRepo.Create(c.Context(), businessModel); err != nil {
		log.Error().Err(err).Str("tin", tinValue(businessModel.TIN)).Msg("Database creation failed")

		// Handle specific error cases
		if err == business.ErrDuplicateTIN {
			return c.Status(http.StatusConflict).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/conflict",
				Title:    "Business Already Exists",
				Status:   http.StatusConflict,
				Detail:   "A business with this TIN already exists",
				Instance: c.Path(),
			})
		}

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to create business in database",
			Instance: c.Path(),
		})
	}

	log.Info().
		Str("business_id", businessModel.ID.String()).
		Str("tin", tinValue(businessModel.TIN)).
		Msg("Business created successfully in database")

	// Async Typesense indexing
	if h.businessSearch != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := h.businessSearch.Index(ctx, businessModel); err != nil {
				log.Error().
					Err(err).
					Str("business_id", businessModel.ID.String()).
					Str("tin", tinValue(businessModel.TIN)).
					Msg("Failed to index business in Typesense")
			}

			log.Info().
				Str("business_id", businessModel.ID.String()).
				Str("tin", tinValue(businessModel.TIN)).
				Msg("Business indexed in Typesense")
		}()
	}

	// Return successful response
	return c.Status(http.StatusCreated).JSON(fiber.Map{
		"data": businessModel,
	})
}

// BulkImportBusinesses handles POST requests for bulk importing businesses via CSV
// @Summary Bulk import businesses
// @Description Import multiple businesses from a CSV file
// @Tags businesses
// @Accept text/csv
// @Produce json
// @Param file formData file true "CSV file containing business data"
// @Success 200 {object} business.CSVImportResult
// @Failure 400 {object} ErrorResponse
// @Failure 413 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses/bulk-import [post]
func (h *BusinessHandler) BulkImportBusinesses(c *fiber.Ctx) error {
	// Log request received
	log.Info().Msg("Bulk import request received")

	// Check content type
	contentType := c.Get("Content-Type")
	if contentType != "text/csv" {
		log.Warn().Str("content_type", contentType).Msg("Invalid content type for bulk import")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Content Type",
			Status:   http.StatusBadRequest,
			Detail:   "Content-Type must be text/csv",
			Instance: c.Path(),
		})
	}

	// Create CSV parser
	parser := business.NewCSVParser()

	// Parse CSV file
	businesses, parseErrors, err := parser.ParseCSVFile(c.Context(), bytes.NewReader(c.Body()))
	if err != nil {
		log.Error().Err(err).Msg("CSV parsing failed")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "CSV Parsing Failed",
			Status:   http.StatusBadRequest,
			Detail:   fmt.Sprintf("Failed to parse CSV file: %v", err),
			Instance: c.Path(),
		})
	}

	log.Info().
		Int("total_rows", len(businesses)+len(parseErrors)).
		Int("valid_rows", len(businesses)).
		Int("invalid_rows", len(parseErrors)).
		Msg("CSV parsing completed")

	// Handle empty file
	if len(businesses) == 0 && len(parseErrors) == 0 {
		log.Warn().Msg("Empty CSV file received")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Empty CSV File",
			Status:   http.StatusBadRequest,
			Detail:   "CSV file contains no data rows",
			Instance: c.Path(),
		})
	}

	// Process businesses in batches
	batchSize := 250 // As per research.md
	var importErrors []*business.CSVParseError
	var duplicates int
	var successful int

	for i := 0; i < len(businesses); i += batchSize {
		end := i + batchSize
		if end > len(businesses) {
			end = len(businesses)
		}

		batch := businesses[i:end]

		// Check for duplicates in this batch
		for _, biz := range batch {
			existing, err := h.businessRepo.GetByTIN(c.Context(), tinValue(biz.TIN))
			if err == nil && existing != nil {
				importErrors = append(importErrors, &business.CSVParseError{
					Row:     0, // Row number not available in this context
					Field:   "tin",
					Message: fmt.Sprintf("TIN %s already exists", tinValue(biz.TIN)),
				})
				duplicates++
				continue
			}
		}

		// Filter out duplicates for database insertion
		var cleanBatch []*business.Business
		for _, biz := range batch {
			hasDuplicate := false
			for _, err := range importErrors {
				if err.Field == "tin" && strings.Contains(err.Message, tinValue(biz.TIN)) {
					hasDuplicate = true
					break
				}
			}
			if !hasDuplicate {
				cleanBatch = append(cleanBatch, biz)
			}
		}

		if len(cleanBatch) > 0 {
			// Insert batch into database
			dbErrors := h.businessRepo.BulkCreate(c.Context(), cleanBatch)

			// Count successful inserts
			for _, dbErr := range dbErrors {
				if dbErr != nil {
					importErrors = append(importErrors, &business.CSVParseError{
						Row:     0, // Row number not available
						Message: fmt.Sprintf("Database error: %v", dbErr),
					})
				} else {
					successful++
				}
			}

			// Async Typesense indexing for successful inserts
			if h.businessSearch != nil && successful > 0 {
				go func(batch []*business.Business) {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
					defer cancel()

					if err := h.businessSearch.BulkIndex(ctx, batch); err != nil {
						log.Error().Err(err).Msg("Failed to index batch in Typesense")
					}
				}(cleanBatch)
			}
		}
	}

	// Prepare import summary
	summary := business.CSVImportSummary{
		TotalRows:      len(businesses) + len(parseErrors),
		Successful:     successful,
		Failed:         len(parseErrors) + len(importErrors),
		Duplicates:     duplicates,
		ProcessingTime: 0, // Will be calculated in future implementation
	}

	// Combine all errors
	allErrors := make([]*business.CSVParseError, 0, len(parseErrors)+len(importErrors))
	allErrors = append(allErrors, parseErrors...)
	allErrors = append(allErrors, importErrors...)

	// Create import result
	result := business.CSVImportResult{
		Summary: summary,
		Errors:  allErrors,
	}

	log.Info().
		Int("total_rows", result.Summary.TotalRows).
		Int("successful", result.Summary.Successful).
		Int("failed", result.Summary.Failed).
		Int("duplicates", result.Summary.Duplicates).
		Msg("Bulk import completed")

	// Return successful response
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"data": result,
	})
}

// UpdateBusiness handles PUT requests for updating existing businesses
// @Summary Update a business
// @Description Update business information with optimistic locking
// @Tags businesses
// @Accept json
// @Produce json
// @Param id path string true "Business UUID"
// @Param business body UpdateBusinessRequest true "Business update data"
// @Success 200 {object} business.Business
// @Failure 400 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 409 {object} ErrorResponse
// @Failure 422 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses/{id} [put]
func (h *BusinessHandler) UpdateBusiness(c *fiber.Ctx) error {
	// Extract business ID from URL parameter
	businessIDStr := c.Params("id")

	// Log request received
	log.Info().
		Str("business_id", businessIDStr).
		Msg("Business update request received")

	// Parse UUID
	businessID, err := uuid.Parse(businessIDStr)
	if err != nil {
		log.Warn().
			Str("business_id", businessIDStr).
			Str("error", err.Error()).
			Msg("Invalid business ID format")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Business ID",
			Status:   http.StatusBadRequest,
			Detail:   "Business ID must be a valid UUID",
			Instance: c.Path(),
		})
	}

	// Parse request body
	var request UpdateBusinessRequest
	if parseErr := c.BodyParser(&request); parseErr != nil {
		log.Warn().Err(parseErr).Msg("Failed to parse request body")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Request Body",
			Status:   http.StatusBadRequest,
			Detail:   "Failed to parse JSON request body",
			Instance: c.Path(),
		})
	}

	log.Info().Interface("request", request).Msg("Request body parsed successfully")

	// Validate request fields
	if validationErrors := validateUpdateBusinessRequest(&request, h.validator); len(validationErrors) > 0 {
		log.Warn().Int("error_count", len(validationErrors)).Msg("Validation failed")

		// Build field-level error response
		fieldErrors := make(map[string]string)
		for _, err := range validationErrors {
			fieldErrors[err.Field] = err.Message
		}

		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/validation-failed",
			"title":  "Validation Failed",
			"status": http.StatusBadRequest,
			"detail": "validation failed for one or more fields",
			"errors": fieldErrors,
		})
	}

	log.Info().Msg("Request validation passed")

	// Get existing business for TIN immutability check and optimistic locking
	existingBusiness, err := h.businessRepo.GetByID(c.Context(), businessID)
	if err != nil {
		if err == business.ErrNotFound {
			log.Warn().Str("business_id", businessID.String()).Msg("Business not found")

			return c.Status(http.StatusNotFound).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/not-found",
				Title:    "Business Not Found",
				Status:   http.StatusNotFound,
				Detail:   "No business found with the provided ID",
				Instance: c.Path(),
			})
		}

		log.Error().
			Str("business_id", businessID.String()).
			Err(err).
			Msg("Failed to retrieve existing business")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to retrieve business information",
			Instance: c.Path(),
		})
	}

	// Check TIN immutability
	if request.TIN != nil && (existingBusiness.TIN == nil || *request.TIN != *existingBusiness.TIN) {
		log.Warn().
			Str("business_id", businessID.String()).
			Str("existing_tin", tinValue(existingBusiness.TIN)).
			Str("attempted_tin", *request.TIN).
			Msg("TIN immutability violation attempted")

		return c.Status(http.StatusUnprocessableEntity).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/unprocessable-entity",
			Title:    "Unprocessable Entity",
			Status:   http.StatusUnprocessableEntity,
			Detail:   "TIN is immutable and cannot be modified",
			Instance: c.Path(),
		})
	}

	log.Info().Str("business_id", businessID.String()).Msg("TIN immutability verified")

	// Check optimistic locking if updated_at is provided
	if request.UpdatedAt != nil {
		providedUpdatedAt, parseErr := time.Parse(time.RFC3339, *request.UpdatedAt)
		if parseErr != nil {
			log.Warn().
				Str("business_id", businessID.String()).
				Str("updated_at", *request.UpdatedAt).
				Msg("Invalid updated_at format")

			return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/bad-request",
				Title:    "Invalid Updated At Format",
				Status:   http.StatusBadRequest,
				Detail:   "updated_at must be in RFC3339 format",
				Instance: c.Path(),
			})
		}

		// Compare timestamps (allowing for small clock skew)
		if providedUpdatedAt.Before(existingBusiness.UpdatedAt.Add(-1 * time.Second)) {
			log.Warn().
				Str("business_id", businessID.String()).
				Str("provided_updated_at", providedUpdatedAt.String()).
				Str("current_updated_at", existingBusiness.UpdatedAt.String()).
				Msg("Optimistic locking conflict detected")

			return c.Status(http.StatusConflict).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/conflict",
				Title:    "Conflict",
				Status:   http.StatusConflict,
				Detail:   "concurrent modification detected. Business was modified by another process.",
				Instance: c.Path(),
			})
		}
	}

	log.Info().Str("business_id", businessID.String()).Msg("Optimistic locking check passed")

	// Convert request to business model
	businessModel, err := updateRequestToBusinessModel(&request, existingBusiness)
	if err != nil {
		log.Error().Err(err).Msg("Failed to convert request to business model")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to process business update",
			Instance: c.Path(),
		})
	}

	// Normalize business data
	business.NormalizeBusiness(businessModel)

	// Update business in database
	log.Info().Str("business_id", businessID.String()).Msg("Updating business in database")

	if err := h.businessRepo.Update(c.Context(), businessModel); err != nil {
		log.Error().Err(err).Str("business_id", businessID.String()).Msg("Database update failed")

		// Handle specific error cases
		if err == business.ErrImmutableField {
			return c.Status(http.StatusUnprocessableEntity).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/unprocessable-entity",
				Title:    "Unprocessable Entity",
				Status:   http.StatusUnprocessableEntity,
				Detail:   "TIN cannot be modified once set",
				Instance: c.Path(),
			})
		}

		if err == business.ErrConflict {
			return c.Status(http.StatusConflict).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/conflict",
				Title:    "Conflict",
				Status:   http.StatusConflict,
				Detail:   "Business was modified by another process. Please refresh and try again.",
				Instance: c.Path(),
			})
		}

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to update business in database",
			Instance: c.Path(),
		})
	}

	log.Info().
		Str("business_id", businessID.String()).
		Str("tin", tinValue(businessModel.TIN)).
		Msg("Business updated successfully in database")

	// Async Typesense re-indexing
	if h.businessSearch != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := h.businessSearch.Index(ctx, businessModel); err != nil {
				log.Error().
					Err(err).
					Str("business_id", businessModel.ID.String()).
					Str("tin", tinValue(businessModel.TIN)).
					Msg("Failed to re-index business in Typesense")
			}

			log.Info().
				Str("business_id", businessModel.ID.String()).
				Str("tin", tinValue(businessModel.TIN)).
				Msg("Business re-indexed in Typesense")
		}()
	}

	// Return successful response
	return c.Status(http.StatusOK).JSON(fiber.Map{
		"data": businessModel,
	})
}

// DeleteBusiness handles DELETE requests for soft deleting businesses
// @Summary Delete business (soft delete)
// @Description Soft delete a business record by marking it as deleted
// @Tags businesses
// @Accept json
// @Produce json
// @Param id path string true "Business UUID"
// @Success 204 "Business deleted successfully"
// @Failure 400 {object} ErrorResponse
// @Failure 401 {object} ErrorResponse
// @Failure 404 {object} ErrorResponse
// @Failure 500 {object} ErrorResponse
// @Router /businesses/{id} [delete]
func (h *BusinessHandler) DeleteBusiness(c *fiber.Ctx) error {
	// Extract business ID from URL parameter
	businessIDStr := c.Params("id")

	// Log request received
	log.Info().
		Str("business_id", businessIDStr).
		Str("path", c.Path()).
		Msg("Business delete request received")

	// Parse UUID
	businessID, err := uuid.Parse(businessIDStr)
	if err != nil {
		log.Warn().
			Str("business_id", businessIDStr).
			Str("error", err.Error()).
			Msg("Invalid business ID format")

		return c.Status(http.StatusBadRequest).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/bad-request",
			Title:    "Invalid Business ID",
			Status:   http.StatusBadRequest,
			Detail:   "Business ID must be a valid UUID",
			Instance: c.Path(),
		})
	}

	log.Info().Str("business_id", businessID.String()).Msg("Business ID format validated successfully")

	// Check if business exists before deleting
	existingBusiness, err := h.businessRepo.GetByID(c.Context(), businessID)
	if err != nil {
		if err == business.ErrNotFound {
			log.Warn().Str("business_id", businessID.String()).Msg("Business not found for deletion")

			return c.Status(http.StatusNotFound).JSON(ErrorResponse{
				Type:     "https://hubel.dev/errors/not-found",
				Title:    "Business Not Found",
				Status:   http.StatusNotFound,
				Detail:   "No business found with the provided ID",
				Instance: c.Path(),
			})
		}

		log.Error().
			Str("business_id", businessID.String()).
			Err(err).
			Msg("Failed to check business existence")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to verify business existence",
			Instance: c.Path(),
		})
	}

	// Check if business is already soft deleted
	if existingBusiness.DeletedAt != nil {
		log.Info().
			Str("business_id", businessID.String()).
			Msg("Business already soft deleted, returning 204")

		// Return 204 No Content for idempotent operation
		return c.SendStatus(http.StatusNoContent)
	}

	// Perform soft delete
	log.Info().Str("business_id", businessID.String()).Msg("Performing soft delete")

	if err := h.businessRepo.SoftDelete(c.Context(), businessID); err != nil {
		log.Error().
			Str("business_id", businessID.String()).
			Err(err).
			Msg("Soft delete failed")

		return c.Status(http.StatusInternalServerError).JSON(ErrorResponse{
			Type:     "https://hubel.dev/errors/internal-server-error",
			Title:    "Internal Server Error",
			Status:   http.StatusInternalServerError,
			Detail:   "Failed to delete business",
			Instance: c.Path(),
		})
	}

	log.Info().
		Str("business_id", businessID.String()).
		Str("tin", tinValue(existingBusiness.TIN)).
		Msg("Business soft deleted successfully")

	// Async Typesense removal
	if h.businessSearch != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := h.businessSearch.Delete(ctx, businessID); err != nil {
				log.Error().
					Err(err).
					Str("business_id", businessID.String()).
					Str("tin", tinValue(existingBusiness.TIN)).
					Msg("Failed to remove business from Typesense")
			} else {
				log.Info().
					Str("business_id", businessID.String()).
					Str("tin", tinValue(existingBusiness.TIN)).
					Msg("Business removed from Typesense")
			}
		}()
	}

	// Return 204 No Content for successful deletion
	return c.SendStatus(http.StatusNoContent)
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

// tinValue returns the TIN for logging, or an empty string for directory rows.
func tinValue(tin *string) string {
	if tin == nil {
		return ""
	}
	return *tin
}

// isValidOperationalStatus checks if the operational status is valid
func isValidOperationalStatus(status business.OperationalStatus) bool {
	switch status {
	case business.Active, business.Inactive, business.Suspended, business.Closed:
		return true
	default:
		return false
	}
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

// validationErrorsFromValidator converts go-playground/validator errors into business.ValidationErrors.
func validationErrorsFromValidator(err error) business.ValidationErrors {
	if err == nil {
		return nil
	}

	var validationErrors business.ValidationErrors
	for _, ve := range err.(validator.ValidationErrors) { //nolint:errorlint // validator returns concrete type
		fieldName := strings.ToLower(ve.Field())
		var errorMessage string

		switch ve.Tag() {
		case "required":
			errorMessage = fmt.Sprintf("%s is required", fieldName)
		case "len":
			if ve.Param() == "10" {
				errorMessage = "TIN must be exactly 10 digits"
			} else {
				errorMessage = fmt.Sprintf("%s must be exactly %s characters", fieldName, ve.Param())
			}
		case "max":
			errorMessage = fmt.Sprintf("%s cannot exceed %s characters", fieldName, ve.Param())
		case "numeric":
			errorMessage = "TIN must contain only digits"
		case "datetime":
			errorMessage = "Registration date must be in YYYY-MM-DD format"
		case "e164":
			errorMessage = "Contact phone must be a valid international phone number"
		case "email":
			errorMessage = "Contact email must be a valid email address"
		case "business_type":
			errorMessage = "Business type must be one of: sole_proprietorship, private_limited_company, public_limited_company, partnership, cooperative" //nolint:lll // error text mirrors specification
		case "operational_status":
			errorMessage = "Operational status must be one of: active, inactive, suspended, dissolved" //nolint:lll // error text mirrors specification
		default:
			errorMessage = fmt.Sprintf("%s is invalid", fieldName)
		}

		validationErrors = append(validationErrors, business.ValidationError{
			Field:   fieldName,
			Message: errorMessage,
			Code:    "INVALID",
		})
	}

	return validationErrors
}

// validateCreateBusinessRequest validates the create business request using go-playground/validator.
func validateCreateBusinessRequest(request *CreateBusinessRequest, validate *validator.Validate) business.ValidationErrors {
	validationErrors := validationErrorsFromValidator(validate.Struct(request))

	// Custom contact validation - at least one contact method required.
	if (request.ContactPhone == nil || *request.ContactPhone == "") &&
		(request.ContactEmail == nil || *request.ContactEmail == "") {
		validationErrors = append(validationErrors, business.ValidationError{
			Field:   "contact",
			Message: "At least one contact method (phone or email) is required",
			Code:    "REQUIRED",
		})
	}

	return validationErrors
}

// validateUpdateBusinessRequest validates the update business request using go-playground/validator.
func validateUpdateBusinessRequest(request *UpdateBusinessRequest, validate *validator.Validate) business.ValidationErrors {
	validationErrors := validationErrorsFromValidator(validate.Struct(request))

	// Custom contact validation - at least one contact method required.
	if (request.ContactPhone == nil || *request.ContactPhone == "") &&
		(request.ContactEmail == nil || *request.ContactEmail == "") {
		validationErrors = append(validationErrors, business.ValidationError{
			Field:   "contact",
			Message: "At least one contact method (phone or email) is required",
			Code:    "REQUIRED",
		})
	}

	return validationErrors
}

// updateRequestToBusinessModel converts update request to business model
func updateRequestToBusinessModel(request *UpdateBusinessRequest, existingBusiness *business.Business) (*business.Business, error) {
	// Parse registration date
	registrationDate, err := time.Parse("2006-01-02", request.RegistrationDate)
	if err != nil {
		return nil, fmt.Errorf("invalid registration date format: %w", err)
	}

	// Create business model from existing business
	businessModel := &business.Business{
		ID:                existingBusiness.ID,
		TIN:               existingBusiness.TIN, // Preserve existing TIN
		RegisteredName:    request.RegisteredName,
		TradeName:         request.TradeName,
		BusinessType:      business.BusinessType(request.BusinessType),
		OperationalStatus: business.OperationalStatus(request.OperationalStatus),
		RegistrationDate:  &registrationDate,
		Address:           request.Address,
		ContactPhone:      request.ContactPhone,
		ContactEmail:      request.ContactEmail,
		// Preserve ingestion/provenance fields that a PUT does not own.
		Website:          existingBusiness.Website,
		DataSource:       existingBusiness.DataSource,
		Sources:          existingBusiness.Sources,
		QualityFlags:     existingBusiness.QualityFlags,
		SourceSyncedAt:   existingBusiness.SourceSyncedAt,
		MergedInto:       existingBusiness.MergedInto,
		RegisteredNameAm: existingBusiness.RegisteredNameAm,
		SourceRegNo:      existingBusiness.SourceRegNo,
		PaidUpCapital:    existingBusiness.PaidUpCapital,
		CreatedAt:        existingBusiness.CreatedAt, // Preserve created timestamp
		UpdatedAt:        existingBusiness.UpdatedAt, // Will be updated by repository
		DeletedAt:        existingBusiness.DeletedAt,
	}

	// If TIN is provided in request (shouldn't happen due to immutability, but handle it)
	if request.TIN != nil {
		businessModel.TIN = request.TIN
	}

	return businessModel, nil
}

// requestToBusinessModel converts create request to business model
func requestToBusinessModel(request *CreateBusinessRequest) (*business.Business, error) {
	// Parse registration date
	registrationDate, err := time.Parse("2006-01-02", request.RegistrationDate)
	if err != nil {
		return nil, fmt.Errorf("invalid registration date format: %w", err)
	}

	// Create business model
	businessModel := &business.Business{
		TIN:               &request.TIN,
		RegisteredName:    request.RegisteredName,
		TradeName:         request.TradeName,
		BusinessType:      business.BusinessType(request.BusinessType),
		OperationalStatus: business.OperationalStatus(request.OperationalStatus),
		RegistrationDate:  &registrationDate,
		Address:           request.Address,
		ContactPhone:      request.ContactPhone,
		ContactEmail:      request.ContactEmail,
	}

	return businessModel, nil
}
