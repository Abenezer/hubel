package membership

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// ClaimService handles business claim operations
type ClaimService struct {
	claimsRepo      ClaimsRepository
	membershipsRepo MembershipsRepository
}

// NewClaimService creates a new claim service
func NewClaimService(claimsRepo ClaimsRepository, membershipsRepo MembershipsRepository) *ClaimService {
	return &ClaimService{
		claimsRepo:      claimsRepo,
		membershipsRepo: membershipsRepo,
	}
}

// CreateClaimRequest represents a request to create a claim
type CreateClaimRequest struct {
	BusinessID uuid.UUID
	UserID     string
}

// CreateClaimResponse represents the response from creating a claim
type CreateClaimResponse struct {
	Claim *Claim
}

// CreateClaim creates a new claim request for a business
func (s *ClaimService) CreateClaim(ctx context.Context, req *CreateClaimRequest) (*CreateClaimResponse, error) {
	// Check if user already has an active membership for this business
	existingMembership, err := s.membershipsRepo.GetByBusinessAndUser(ctx, req.BusinessID, req.UserID)
	if err != nil {
		return nil, err
	}
	if existingMembership != nil {
		return nil, ErrAlreadyMember
	}

	// Check if there's already an active claim for this business
	existingClaim, err := s.claimsRepo.GetByBusinessID(ctx, req.BusinessID)
	if err != nil {
		return nil, err
	}
	if existingClaim != nil {
		return nil, ErrBusinessAlreadyClaimed
	}

	// Create the claim
	claim := &Claim{
		BusinessID:      req.BusinessID,
		RequesterUserID: req.UserID,
		Status:          "pending",
		RequestedAt:     time.Now(),
	}

	err = s.claimsRepo.Create(ctx, claim)
	if err != nil {
		// Check if it's a unique constraint violation (business already claimed)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			return nil, ErrBusinessAlreadyClaimed
		}
		return nil, err
	}

	return &CreateClaimResponse{
		Claim: claim,
	}, nil
}

// GetMyClaims retrieves all claims for a user
func (s *ClaimService) GetMyClaims(ctx context.Context, userID string) ([]Claim, error) {
	return s.claimsRepo.GetByRequester(ctx, userID)
}

// Service errors
var (
	ErrAlreadyMember          = errors.New("user is already a member of this business")
	ErrBusinessAlreadyClaimed = errors.New("business is already claimed or has an active claim")
)
