package membership

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// ClaimReviewService handles claim review operations
type ClaimReviewService struct {
	claimsRepo      ClaimsRepository
	membershipsRepo MembershipsRepository
	claimApprover   ClaimApprover
}

// NewClaimReviewService creates a new claim review service. The optional
// approver owns the transactional approval writes, including the owner source
// and phone rows; without one the service keeps its legacy membership-only
// path for callers that have no shared-spine storage.
func NewClaimReviewService(claimsRepo ClaimsRepository, membershipsRepo MembershipsRepository, approvers ...ClaimApprover) *ClaimReviewService {
	service := &ClaimReviewService{
		claimsRepo:      claimsRepo,
		membershipsRepo: membershipsRepo,
	}
	if len(approvers) > 0 {
		service.claimApprover = approvers[0]
	}
	return service
}

// ReviewClaimRequest represents a request to review a claim
type ReviewClaimRequest struct {
	ClaimID          uuid.UUID
	Decision         string // "approve" or "reject"
	ReviewedByUserID string
	RejectionReason  *string
}

// ReviewClaimResponse represents the response from reviewing a claim
type ReviewClaimResponse struct {
	Claim *Claim
}

// ReviewClaim reviews a claim (approve or reject)
func (s *ClaimReviewService) ReviewClaim(ctx context.Context, req *ReviewClaimRequest) (*ReviewClaimResponse, error) {
	// Get the claim
	claim, err := s.claimsRepo.GetByID(ctx, req.ClaimID)
	if err != nil {
		return nil, err
	}

	// Validate claim status
	if claim.Status != "pending" {
		return nil, ErrInvalidClaimStatus
	}

	// Process based on decision
	var newStatus string
	var rejectionReason *string

	switch req.Decision {
	case "approve":
		newStatus = "approved"

		if s.claimApprover != nil {
			// Membership, claim status, owner source, and owner phone commit
			// together so an approved claim is always visible to ingestion.
			if err := s.claimApprover.ApproveClaim(ctx, claim, req.ReviewedByUserID); err != nil {
				return nil, err
			}
			break
		}

		// Create membership for the requester
		membership := &Membership{
			BusinessID: claim.BusinessID,
			UserID:     claim.RequesterUserID,
			Role:       RoleOwner,
		}

		err = s.membershipsRepo.Create(ctx, membership)
		if err != nil {
			return nil, err
		}

	case "reject":
		newStatus = "rejected"
		rejectionReason = req.RejectionReason

	default:
		return nil, ErrInvalidDecision
	}

	if s.claimApprover == nil || req.Decision != "approve" {
		// Update claim status
		err = s.claimsRepo.UpdateStatus(ctx, req.ClaimID, newStatus, &req.ReviewedByUserID, rejectionReason)
		if err != nil {
			return nil, err
		}
	}

	// Get updated claim
	updatedClaim, err := s.claimsRepo.GetByID(ctx, req.ClaimID)
	if err != nil {
		return nil, err
	}

	return &ReviewClaimResponse{
		Claim: updatedClaim,
	}, nil
}

// Service errors
var (
	ErrInvalidClaimStatus = errors.New("claim is not in pending status")
	ErrInvalidDecision    = errors.New("invalid decision, must be approve or reject")
)
