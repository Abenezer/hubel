// Package handlers contains HTTP handlers for the Business Registry API.
package handlers

import (
	"errors"
	"hubel/server/internal/api/middleware"
	"hubel/server/internal/membership"
	"net/http"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// ClaimsHandler will handle membership claim HTTP endpoints.
//
// Phase 2 only wires routes and provides Not Implemented stubs so that
// contracts can be exercised; full implementations are added in later phases
// (see specs/002-business-onboarding/tasks.md).
type ClaimsHandler struct {
	claimService       *membership.ClaimService
	claimReviewService *membership.ClaimReviewService
}

// NewClaimsHandler creates a new ClaimsHandler instance.
func NewClaimsHandler(claimService *membership.ClaimService, claimReviewService *membership.ClaimReviewService) *ClaimsHandler {
	return &ClaimsHandler{
		claimService:       claimService,
		claimReviewService: claimReviewService,
	}
}

// RequestClaim handles POST /businesses/{businessId}/claim
func (h *ClaimsHandler) RequestClaim(c *fiber.Ctx) error {
	// Extract business ID from URL parameter
	businessIDStr := c.Params("businessId")
	businessID, err := uuid.Parse(businessIDStr)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/bad-request",
			"title":  "Invalid Business ID",
			"status": http.StatusBadRequest,
			"detail": "Business ID must be a valid UUID",
		})
	}

	// Get user identity from context
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/unauthorized",
			"title":  "Unauthorized",
			"status": http.StatusUnauthorized,
			"detail": "Authentication required",
		})
	}

	// Create claim request
	req := &membership.CreateClaimRequest{
		BusinessID: businessID,
		UserID:     identity.UserID,
	}

	// Call claim service
	response, err := h.claimService.CreateClaim(c.Context(), req)
	if err != nil {
		// Handle specific errors
		if errors.Is(err, membership.ErrAlreadyMember) {
			return c.Status(http.StatusConflict).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/conflict",
				"title":  "Already Member",
				"status": http.StatusConflict,
				"detail": "User is already a member of this business",
			})
		}
		if errors.Is(err, membership.ErrBusinessAlreadyClaimed) {
			return c.Status(http.StatusConflict).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/conflict",
				"title":  "Business Already Claimed",
				"status": http.StatusConflict,
				"detail": "Business is already claimed or has an active claim",
			})
		}

		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/internal-server-error",
			"title":  "Internal Server Error",
			"status": http.StatusInternalServerError,
			"detail": "Failed to create claim",
		})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{
		"data": response.Claim,
	})
}

// ListMyClaims handles GET /claims/me
func (h *ClaimsHandler) ListMyClaims(c *fiber.Ctx) error {
	// Get user identity from context
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/unauthorized",
			"title":  "Unauthorized",
			"status": http.StatusUnauthorized,
			"detail": "Authentication required",
		})
	}

	// Get claims for the user
	claims, err := h.claimService.GetMyClaims(c.Context(), identity.UserID)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/internal-server-error",
			"title":  "Internal Server Error",
			"status": http.StatusInternalServerError,
			"detail": "Failed to retrieve claims",
		})
	}

	return c.JSON(fiber.Map{
		"items": claims,
	})
}

// ReviewClaim handles POST /admin/claims/{claimId}/review
func (h *ClaimsHandler) ReviewClaim(c *fiber.Ctx) error {
	// Extract claim ID from URL parameter
	claimIDStr := c.Params("claimId")
	claimID, err := uuid.Parse(claimIDStr)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/bad-request",
			"title":  "Invalid Claim ID",
			"status": http.StatusBadRequest,
			"detail": "Claim ID must be a valid UUID",
		})
	}

	// Parse request body
	var requestBody struct {
		Decision        string  `json:"decision"`
		RejectionReason *string `json:"rejection_reason,omitempty"`
	}

	if err := c.BodyParser(&requestBody); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/bad-request",
			"title":  "Invalid Request Body",
			"status": http.StatusBadRequest,
			"detail": "Failed to parse JSON request body",
		})
	}

	// Get user identity from context
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/unauthorized",
			"title":  "Unauthorized",
			"status": http.StatusUnauthorized,
			"detail": "Authentication required",
		})
	}

	// Create review request
	req := &membership.ReviewClaimRequest{
		ClaimID:          claimID,
		Decision:         requestBody.Decision,
		ReviewedByUserID: identity.UserID,
		RejectionReason:  requestBody.RejectionReason,
	}

	// Call claim review service
	response, err := h.claimReviewService.ReviewClaim(c.Context(), req)
	if err != nil {
		// Handle specific errors
		if errors.Is(err, membership.ErrInvalidClaimStatus) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/bad-request",
				"title":  "Invalid Claim Status",
				"status": http.StatusBadRequest,
				"detail": "Claim is not in pending status",
			})
		}
		if errors.Is(err, membership.ErrInvalidDecision) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{
				"type":   "https://hubel.dev/errors/bad-request",
				"title":  "Invalid Decision",
				"status": http.StatusBadRequest,
				"detail": "Decision must be approve or reject",
			})
		}

		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{
			"type":   "https://hubel.dev/errors/internal-server-error",
			"title":  "Internal Server Error",
			"status": http.StatusInternalServerError,
			"detail": "Failed to review claim",
		})
	}

	return c.JSON(fiber.Map{
		"data": response.Claim,
	})
}
