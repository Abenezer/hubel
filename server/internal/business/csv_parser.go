package business

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
)

// CSVParser handles parsing of CSV files for bulk business import
// Expected CSV format matches the Business model structure
type CSVParser struct {
	// No external dependencies needed - uses package-level validation functions
}

// NewCSVParser creates a new CSV parser instance
func NewCSVParser() *CSVParser {
	return &CSVParser{}
}

// ParseCSVFile parses a CSV file and returns business records with validation results
func (p *CSVParser) ParseCSVFile(ctx context.Context, reader io.Reader) ([]*Business, []*CSVParseError, error) {
	csvReader := csv.NewReader(reader)

	// Read and validate header
	header, err := csvReader.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read CSV header: %w", err)
	}

	if err := validateCSVHeader(header); err != nil {
		return nil, nil, fmt.Errorf("invalid CSV header: %w", err)
	}

	var businesses []*Business
	var parseErrors []*CSVParseError
	rowNumber := 2 // Start from row 2 (row 1 is header)

	// Read and parse data rows
	for {
		row, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			parseErrors = append(parseErrors, &CSVParseError{
				Row:     rowNumber,
				Message: fmt.Sprintf("failed to read CSV row: %v", err),
			})
			rowNumber++
			continue
		}

		business, validationErrors := p.parseCSVRow(rowNumber, row)
		if len(validationErrors) > 0 {
			parseErrors = append(parseErrors, validationErrors...)
		} else {
			businesses = append(businesses, business)
		}
		rowNumber++
	}

	return businesses, parseErrors, nil
}

// parseCSVRow parses a single CSV row into a Business object
func (p *CSVParser) parseCSVRow(rowNumber int, row []string) (*Business, []*CSVParseError) {
	if len(row) < 8 {
		return nil, []*CSVParseError{
			{
				Row:     rowNumber,
				Field:   "row",
				Message: fmt.Sprintf("row has insufficient columns: expected at least 8, got %d", len(row)),
			},
		}
	}

	business := &Business{}
	var errors []*CSVParseError

	// Parse required fields
	business.RegisteredName = strings.TrimSpace(row[0])
	if business.RegisteredName == "" {
		errors = append(errors, &CSVParseError{
			Row:     rowNumber,
			Field:   "registered_name",
			Message: "registered name is required",
		})
	}

	tin := strings.TrimSpace(row[1])
	business.TIN = &tin
	if tinErr := validateTIN(business.TIN); tinErr != nil {
		errors = append(errors, &CSVParseError{
			Row:     rowNumber,
			Field:   "tin",
			Message: tinErr.Error(),
		})
	}

	businessType := strings.TrimSpace(row[2])
	if businessType == "" {
		errors = append(errors, &CSVParseError{
			Row:     rowNumber,
			Field:   "business_type",
			Message: "business type is required",
		})
	} else {
		business.BusinessType = BusinessType(businessType)
		if !isValidBusinessType(business.BusinessType) {
			errors = append(errors, &CSVParseError{
				Row:     rowNumber,
				Field:   "business_type",
				Message: "invalid business type",
			})
		}
	}

	operationalStatus := strings.TrimSpace(row[3])
	if operationalStatus == "" {
		errors = append(errors, &CSVParseError{
			Row:     rowNumber,
			Field:   "operational_status",
			Message: "operational status is required",
		})
	} else {
		business.OperationalStatus = OperationalStatus(operationalStatus)
		if !isValidOperationalStatus(business.OperationalStatus) {
			errors = append(errors, &CSVParseError{
				Row:     rowNumber,
				Field:   "operational_status",
				Message: "invalid operational status",
			})
		}
	}

	// Parse registration date
	regDateStr := strings.TrimSpace(row[4])
	if regDateStr == "" {
		errors = append(errors, &CSVParseError{
			Row:     rowNumber,
			Field:   "registration_date",
			Message: "registration date is required",
		})
	} else {
		regDate, err := time.Parse("2006-01-02", regDateStr)
		if err != nil {
			errors = append(errors, &CSVParseError{
				Row:     rowNumber,
				Field:   "registration_date",
				Message: "registration date must be in YYYY-MM-DD format",
			})
		} else {
			business.RegistrationDate = &regDate
		}
	}

	// Parse optional fields
	business.Address = strings.TrimSpace(row[5])
	if business.Address == "" {
		errors = append(errors, &CSVParseError{
			Row:     rowNumber,
			Field:   "address",
			Message: "address is required",
		})
	}

	// Parse contact phone (optional)
	if len(row) > 6 && strings.TrimSpace(row[6]) != "" {
		phone := strings.TrimSpace(row[6])
		business.ContactPhone = &phone
	}

	// Parse contact email (optional)
	if len(row) > 7 && strings.TrimSpace(row[7]) != "" {
		email := strings.TrimSpace(row[7])
		business.ContactEmail = &email
	}

	// Generate UUID for new business
	business.ID = uuid.New()
	business.CreatedAt = time.Now()
	business.UpdatedAt = time.Now()

	return business, errors
}

// validateCSVHeader validates the CSV header format
func validateCSVHeader(header []string) error {
	expectedHeader := []string{
		"registered_name",
		"tin",
		"business_type",
		"operational_status",
		"registration_date",
		"address",
		"contact_phone",
		"contact_email",
	}

	if len(header) < len(expectedHeader) {
		return fmt.Errorf("CSV header has insufficient columns: expected %d, got %d", len(expectedHeader), len(header))
	}

	for i, expectedField := range expectedHeader {
		if strings.ToLower(strings.TrimSpace(header[i])) != expectedField {
			return fmt.Errorf("CSV header field %d: expected '%s', got '%s'", i+1, expectedField, header[i])
		}
	}

	return nil
}

// CSVParseError represents an error encountered during CSV parsing
// Includes row number and field information for detailed error reporting
type CSVParseError struct {
	Row     int    `json:"row"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

// CSVImportSummary represents the summary of a CSV import operation
type CSVImportSummary struct {
	TotalRows      int `json:"total_rows"`
	Successful     int `json:"successful"`
	Failed         int `json:"failed"`
	Duplicates     int `json:"duplicates"`
	ProcessingTime int `json:"processing_time_ms"` // Time taken in milliseconds
}

// CSVImportResult represents the complete result of a CSV import operation
type CSVImportResult struct {
	Summary  CSVImportSummary `json:"summary"`
	Errors   []*CSVParseError `json:"errors,omitempty"`
	Warnings []string         `json:"warnings,omitempty"`
}

// isValidBusinessType checks if a business type is valid
func isValidBusinessType(bt BusinessType) bool {
	switch bt {
	case SoleProprietorship, Partnership, PrivateLimitedCompany, Cooperative, NGO, GovernmentEntity:
		return true
	default:
		return false
	}
}

// isValidOperationalStatus checks if an operational status is valid
func isValidOperationalStatus(os OperationalStatus) bool {
	switch os {
	case Active, Inactive, Suspended, Closed:
		return true
	default:
		return false
	}
}
