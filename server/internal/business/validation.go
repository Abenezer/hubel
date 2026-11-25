package business

import (
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
)

// ValidationError represents a field-level validation error
type ValidationError struct {
	Field   string
	Message string
	Code    string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("field %s: %s", e.Field, e.Message)
}

// ValidationErrors represents a collection of validation errors
type ValidationErrors []ValidationError

func (ve ValidationErrors) Error() string {
	if len(ve) == 0 {
		return ""
	}
	messages := make([]string, len(ve))
	for i, err := range ve {
		messages[i] = err.Error()
	}
	return "validation failed: " + strings.Join(messages, "; ")
}

// ValidateBusiness validates a business entity according to the business rules
func ValidateBusiness(business *Business) ValidationErrors {
	var errors ValidationErrors

	// TIN validation
	if err := validateTIN(business.TIN); err != nil {
		errors = append(errors, *err)
	}

	// Registered name validation
	if err := validateRegisteredName(business.RegisteredName); err != nil {
		errors = append(errors, *err)
	}

	// Trade name validation (if provided)
	if business.TradeName != nil {
		if err := validateTradeName(*business.TradeName); err != nil {
			errors = append(errors, *err)
		}
	}

	// Business type validation
	if err := validateBusinessType(business.BusinessType); err != nil {
		errors = append(errors, *err)
	}

	// Operational status validation
	if err := validateOperationalStatus(business.OperationalStatus); err != nil {
		errors = append(errors, *err)
	}

	// Registration date validation
	if err := validateRegistrationDate(business.RegistrationDate); err != nil {
		errors = append(errors, *err)
	}

	// Address validation
	if err := validateAddress(business.Address); err != nil {
		errors = append(errors, *err)
	}

	// Contact validation
	if err := validateContact(business.ContactPhone, business.ContactEmail); err != nil {
		errors = append(errors, *err)
	}

	return errors
}

// validateTIN validates the Tax Identification Number format
func validateTIN(tin *string) *ValidationError {
	if tin == nil || *tin == "" {
		return &ValidationError{
			Field:   "tin",
			Message: "TIN is required",
			Code:    "REQUIRED",
		}
	}

	// Default pattern: 10 digits (may vary by jurisdiction)
	tinPattern := regexp.MustCompile(`^\d{10}$`)
	if !tinPattern.MatchString(*tin) {
		return &ValidationError{
			Field:   "tin",
			Message: "TIN must be exactly 10 digits",
			Code:    "INVALID_FORMAT",
		}
	}

	return nil
}

// validateRegisteredName validates the registered business name
func validateRegisteredName(name string) *ValidationError {
	if name == "" {
		return &ValidationError{
			Field:   "registered_name",
			Message: "Registered name is required",
			Code:    "REQUIRED",
		}
	}

	if len(name) > 512 {
		return &ValidationError{
			Field:   "registered_name",
			Message: "Registered name cannot exceed 512 characters",
			Code:    "TOO_LONG",
		}
	}

	// Allow Unicode letters, numbers, spaces, hyphens, apostrophes, periods, ampersand
	namePattern := regexp.MustCompile(`^[a-zA-Z0-9\s\-'.&]+$`)
	if !namePattern.MatchString(name) {
		return &ValidationError{
			Field:   "registered_name",
			Message: "Registered name contains invalid characters",
			Code:    "INVALID_CHARS",
		}
	}

	return nil
}

// validateTradeName validates the trade name (doing business as)
func validateTradeName(name string) *ValidationError {
	if len(name) > 512 {
		return &ValidationError{
			Field:   "trade_name",
			Message: "Trade name cannot exceed 512 characters",
			Code:    "TOO_LONG",
		}
	}

	// Allow empty string (optional field) and validate character pattern
	if name != "" {
		// Same pattern as registered name but allow empty
		namePattern := regexp.MustCompile(`^[a-zA-Z0-9\s\-'.]+$`)
		if !namePattern.MatchString(name) {
			return &ValidationError{
				Field:   "trade_name",
				Message: "Trade name contains invalid characters",
				Code:    "INVALID_CHARS",
			}
		}
	}

	return nil
}

// validateBusinessType validates the business type enum
func validateBusinessType(businessType BusinessType) *ValidationError {
	validTypes := []BusinessType{
		SoleProprietorship,
		Partnership,
		PrivateLimitedCompany,
		Cooperative,
		NGO,
		GovernmentEntity,
	}

	for _, validType := range validTypes {
		if businessType == validType {
			return nil
		}
	}

	return &ValidationError{
		Field:   "business_type",
		Message: "Invalid business type",
		Code:    "INVALID",
	}
}

// validateOperationalStatus validates the operational status enum
func validateOperationalStatus(status OperationalStatus) *ValidationError {
	validStatuses := []OperationalStatus{
		Active,
		Inactive,
		Suspended,
		Closed,
	}

	for _, validStatus := range validStatuses {
		if status == validStatus {
			return nil
		}
	}

	return &ValidationError{
		Field:   "operational_status",
		Message: "Invalid operational status",
		Code:    "INVALID",
	}
}

// validateRegistrationDate validates the registration date
func validateRegistrationDate(date *time.Time) *ValidationError {
	if date == nil {
		return &ValidationError{
			Field:   "registration_date",
			Message: "Registration date is required",
			Code:    "REQUIRED",
		}
	}

	// Cannot be in the future
	if date.After(time.Now()) {
		return &ValidationError{
			Field:   "registration_date",
			Message: "Registration date cannot be in the future",
			Code:    "FUTURE_DATE",
		}
	}

	// Cannot be before 1900-01-01
	minDate := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	if date.Before(minDate) {
		return &ValidationError{
			Field:   "registration_date",
			Message: "Registration date is too far in the past",
			Code:    "INVALID_DATE",
		}
	}

	return nil
}

// validateAddress validates the business address
func validateAddress(address string) *ValidationError {
	if address == "" {
		return &ValidationError{
			Field:   "address",
			Message: "Address is required",
			Code:    "REQUIRED",
		}
	}

	if len(address) > 2000 {
		return &ValidationError{
			Field:   "address",
			Message: "Address cannot exceed 2000 characters",
			Code:    "TOO_LONG",
		}
	}

	return nil
}

// validateContact validates that at least one contact method is provided
func validateContact(phone, email *string) *ValidationError {
	// At least one contact method must be provided
	if (phone == nil || *phone == "") && (email == nil || *email == "") {
		return &ValidationError{
			Field:   "contact",
			Message: "At least one contact method (phone or email) is required",
			Code:    "REQUIRED",
		}
	}

	// Validate phone if provided
	if phone != nil && *phone != "" {
		if err := validatePhone(*phone); err != nil {
			return err
		}
	}

	// Validate email if provided
	if email != nil && *email != "" {
		if err := validateEmail(*email); err != nil {
			return err
		}
	}

	return nil
}

// validatePhone validates the contact phone number
func validatePhone(phone string) *ValidationError {
	if len(phone) > 20 {
		return &ValidationError{
			Field:   "contact_phone",
			Message: "Phone number cannot exceed 20 characters",
			Code:    "TOO_LONG",
		}
	}

	// Allow digits, spaces, hyphens, parentheses, plus sign
	phonePattern := regexp.MustCompile(`^[\d\s\-()+]+$`)
	if !phonePattern.MatchString(phone) {
		return &ValidationError{
			Field:   "contact_phone",
			Message: "Phone number contains invalid characters",
			Code:    "INVALID_CHARS",
		}
	}

	return nil
}

// validateEmail validates the contact email address
func validateEmail(email string) *ValidationError {
	if len(email) > 100 {
		return &ValidationError{
			Field:   "contact_email",
			Message: "Email address cannot exceed 100 characters",
			Code:    "TOO_LONG",
		}
	}

	// Use Go's built-in email validation
	_, err := mail.ParseAddress(email)
	if err != nil {
		return &ValidationError{
			Field:   "contact_email",
			Message: "Invalid email format",
			Code:    "INVALID_FORMAT",
		}
	}

	return nil
}

// ValidateStateTransition validates that operational status transitions are allowed
func ValidateStateTransition(from, to OperationalStatus) error {
	// Define allowed transitions
	allowedTransitions := map[OperationalStatus][]OperationalStatus{
		Active:    {Inactive, Suspended, Closed},
		Inactive:  {Active, Closed},
		Suspended: {Active, Closed},
		Closed:    {}, // Terminal state
	}

	allowed, exists := allowedTransitions[from]
	if !exists {
		return errors.New("invalid current status")
	}

	for _, validTo := range allowed {
		if to == validTo {
			return nil
		}
	}

	return errors.New("invalid state transition")
}

// NormalizeBusiness normalizes business fields (trim whitespace, etc.)
func NormalizeBusiness(business *Business) {
	// Trim whitespace from string fields
	if business.TIN != nil {
		trimmed := strings.TrimSpace(*business.TIN)
		business.TIN = &trimmed
	}
	business.RegisteredName = strings.TrimSpace(business.RegisteredName)

	if business.TradeName != nil {
		trimmed := strings.TrimSpace(*business.TradeName)
		business.TradeName = &trimmed
	}

	business.Address = strings.TrimSpace(business.Address)

	if business.ContactPhone != nil {
		trimmed := strings.TrimSpace(*business.ContactPhone)
		business.ContactPhone = &trimmed
	}

	if business.ContactEmail != nil {
		trimmed := strings.TrimSpace(*business.ContactEmail)
		business.ContactEmail = &trimmed
	}
}
