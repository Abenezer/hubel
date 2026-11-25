package business

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateTIN(t *testing.T) {
	t.Run("valid TIN", func(t *testing.T) {
		err := validateTIN(stringPtr("1234567890"))
		assert.Nil(t, err)
	})

	t.Run("empty TIN", func(t *testing.T) {
		err := validateTIN(stringPtr(""))
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "tin", err.Field)
	})

	t.Run("nil TIN", func(t *testing.T) {
		err := validateTIN(nil)
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "tin", err.Field)
	})

	t.Run("TIN too short", func(t *testing.T) {
		err := validateTIN(stringPtr("123456789"))
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_FORMAT", err.Code)
		assert.Equal(t, "tin", err.Field)
	})

	t.Run("TIN too long", func(t *testing.T) {
		err := validateTIN(stringPtr("12345678901"))
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_FORMAT", err.Code)
		assert.Equal(t, "tin", err.Field)
	})

	t.Run("TIN with letters", func(t *testing.T) {
		err := validateTIN(stringPtr("123456789A"))
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_FORMAT", err.Code)
		assert.Equal(t, "tin", err.Field)
	})
}

func TestValidateRegisteredName(t *testing.T) {
	t.Run("valid name", func(t *testing.T) {
		err := validateRegisteredName("Addis Ababa Coffee Export PLC")
		assert.Nil(t, err)
	})

	t.Run("empty name", func(t *testing.T) {
		err := validateRegisteredName("")
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "registered_name", err.Field)
	})

	t.Run("name too long", func(t *testing.T) {
		longName := ""
		for i := 0; i < 513; i++ {
			longName += "a"
		}
		err := validateRegisteredName(longName)
		require.NotNil(t, err)
		assert.Equal(t, "TOO_LONG", err.Code)
		assert.Equal(t, "registered_name", err.Field)
	})

	t.Run("name with invalid characters", func(t *testing.T) {
		err := validateRegisteredName("Addis@Ababa")
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_CHARS", err.Code)
		assert.Equal(t, "registered_name", err.Field)
	})

	t.Run("name with valid special characters", func(t *testing.T) {
		err := validateRegisteredName("Addis-Ababa's Coffee & Tea PLC")
		assert.Nil(t, err)
	})
}

func TestValidateTradeName(t *testing.T) {
	t.Run("valid trade name", func(t *testing.T) {
		err := validateTradeName("AA Coffee")
		assert.Nil(t, err)
	})

	t.Run("empty trade name", func(t *testing.T) {
		err := validateTradeName("")
		assert.Nil(t, err) // Empty trade name is allowed (optional field)
	})

	t.Run("trade name too long", func(t *testing.T) {
		longName := ""
		for i := 0; i < 513; i++ {
			longName += "a"
		}
		err := validateTradeName(longName)
		require.NotNil(t, err)
		assert.Equal(t, "TOO_LONG", err.Code)
		assert.Equal(t, "trade_name", err.Field)
	})

	t.Run("trade name with invalid characters", func(t *testing.T) {
		err := validateTradeName("AA@Coffee")
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_CHARS", err.Code)
		assert.Equal(t, "trade_name", err.Field)
	})
}

func TestValidateBusinessType(t *testing.T) {
	t.Run("valid business types", func(t *testing.T) {
		validTypes := []BusinessType{
			SoleProprietorship,
			Partnership,
			PrivateLimitedCompany,
			Cooperative,
			NGO,
			GovernmentEntity,
		}

		for _, businessType := range validTypes {
			err := validateBusinessType(businessType)
			assert.Nil(t, err, "should be valid for type %s", businessType)
		}
	})

	t.Run("invalid business type", func(t *testing.T) {
		err := validateBusinessType(BusinessType("invalid_type"))
		require.NotNil(t, err)
		assert.Equal(t, "INVALID", err.Code)
		assert.Equal(t, "business_type", err.Field)
	})
}

func TestValidateOperationalStatus(t *testing.T) {
	t.Run("valid operational statuses", func(t *testing.T) {
		validStatuses := []OperationalStatus{
			Active,
			Inactive,
			Suspended,
			Closed,
		}

		for _, status := range validStatuses {
			err := validateOperationalStatus(status)
			assert.Nil(t, err, "should be valid for status %s", status)
		}
	})

	t.Run("invalid operational status", func(t *testing.T) {
		err := validateOperationalStatus(OperationalStatus("invalid_status"))
		require.NotNil(t, err)
		assert.Equal(t, "INVALID", err.Code)
		assert.Equal(t, "operational_status", err.Field)
	})
}

func TestValidateRegistrationDate(t *testing.T) {
	t.Run("valid registration date", func(t *testing.T) {
		date := time.Now().AddDate(-1, 0, 0) // 1 year ago
		err := validateRegistrationDate(&date)
		assert.Nil(t, err)
	})

	t.Run("zero date", func(t *testing.T) {
		var date *time.Time
		err := validateRegistrationDate(date)
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "registration_date", err.Field)
	})

	t.Run("future date", func(t *testing.T) {
		date := time.Now().AddDate(0, 0, 1) // Tomorrow
		err := validateRegistrationDate(&date)
		require.NotNil(t, err)
		assert.Equal(t, "FUTURE_DATE", err.Code)
		assert.Equal(t, "registration_date", err.Field)
	})

	t.Run("date too far in past", func(t *testing.T) {
		date := time.Date(1899, 12, 31, 0, 0, 0, 0, time.UTC)
		err := validateRegistrationDate(&date)
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_DATE", err.Code)
		assert.Equal(t, "registration_date", err.Field)
	})

	t.Run("valid old date", func(t *testing.T) {
		date := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
		err := validateRegistrationDate(&date)
		assert.Nil(t, err)
	})
}

func TestValidateAddress(t *testing.T) {
	t.Run("valid address", func(t *testing.T) {
		err := validateAddress("Bole Road, Addis Ababa, Ethiopia")
		assert.Nil(t, err)
	})

	t.Run("empty address", func(t *testing.T) {
		err := validateAddress("")
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "address", err.Field)
	})

	t.Run("address too long", func(t *testing.T) {
		longAddress := ""
		for i := 0; i < 2001; i++ {
			longAddress += "a"
		}
		err := validateAddress(longAddress)
		require.NotNil(t, err)
		assert.Equal(t, "TOO_LONG", err.Code)
		assert.Equal(t, "address", err.Field)
	})
}

func TestValidateContact(t *testing.T) {
	t.Run("valid contact with phone", func(t *testing.T) {
		phone := "+251911234567"
		err := validateContact(&phone, nil)
		assert.Nil(t, err)
	})

	t.Run("valid contact with email", func(t *testing.T) {
		email := "contact@example.com"
		err := validateContact(nil, &email)
		assert.Nil(t, err)
	})

	t.Run("valid contact with both", func(t *testing.T) {
		phone := "+251911234567"
		email := "contact@example.com"
		err := validateContact(&phone, &email)
		assert.Nil(t, err)
	})

	t.Run("no contact methods", func(t *testing.T) {
		err := validateContact(nil, nil)
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "contact", err.Field)
	})

	t.Run("empty contact methods", func(t *testing.T) {
		emptyPhone := ""
		emptyEmail := ""
		err := validateContact(&emptyPhone, &emptyEmail)
		require.NotNil(t, err)
		assert.Equal(t, "REQUIRED", err.Code)
		assert.Equal(t, "contact", err.Field)
	})

	t.Run("invalid phone format", func(t *testing.T) {
		phone := "invalid-phone@#$"
		err := validateContact(&phone, nil)
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_CHARS", err.Code)
		assert.Equal(t, "contact_phone", err.Field)
	})

	t.Run("phone too long", func(t *testing.T) {
		phone := ""
		for i := 0; i < 21; i++ {
			phone += "1"
		}
		err := validateContact(&phone, nil)
		require.NotNil(t, err)
		assert.Equal(t, "TOO_LONG", err.Code)
		assert.Equal(t, "contact_phone", err.Field)
	})

	t.Run("invalid email format", func(t *testing.T) {
		email := "invalid-email"
		err := validateContact(nil, &email)
		require.NotNil(t, err)
		assert.Equal(t, "INVALID_FORMAT", err.Code)
		assert.Equal(t, "contact_email", err.Field)
	})

	t.Run("email too long", func(t *testing.T) {
		email := ""
		for i := 0; i < 101; i++ {
			email += "a"
		}
		email += "@example.com"
		err := validateContact(nil, &email)
		require.NotNil(t, err)
		assert.Equal(t, "TOO_LONG", err.Code)
		assert.Equal(t, "contact_email", err.Field)
	})

	t.Run("valid email formats", func(t *testing.T) {
		validEmails := []string{
			"simple@example.com",
			"very.common@example.com",
			"disposable.style.email.with+symbol@example.com",
			"other.email-with-hyphen@example.com",
			"fully-qualified-domain@example.com",
			"user.name+tag+sorting@example.com",
			"x@example.com",
			"example-indeed@strange-example.com",
			"admin@mailserver1",
			"example@s.example",
			"mailhost!username@example.org",
			"user%example.com@example.org",
		}

		for _, email := range validEmails {
			err := validateContact(nil, &email)
			assert.Nil(t, err, "should be valid for email %s", email)
		}
	})
}

func TestValidateBusiness(t *testing.T) {
	t.Run("valid business", func(t *testing.T) {
		business := &Business{
			TIN:               stringPtr("1234567890"),
			RegisteredName:    "Addis Ababa Coffee Export PLC",
			TradeName:         stringPtr("AA Coffee"),
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
			RegistrationDate:  timePtr(time.Now().AddDate(-1, 0, 0)),
			Address:           "Bole Road, Addis Ababa, Ethiopia",
			ContactPhone:      stringPtr("+251911234567"),
			ContactEmail:      stringPtr("contact@example.com"),
		}

		errors := ValidateBusiness(business)
		assert.Empty(t, errors)
	})

	t.Run("business with multiple validation errors", func(t *testing.T) {
		business := &Business{
			TIN:               stringPtr(""),                        // Invalid: empty
			RegisteredName:    "",                                   // Invalid: empty
			TradeName:         stringPtr("AA@Coffee"),               // Invalid: invalid chars
			BusinessType:      BusinessType("invalid_type"),         // Invalid: not in enum
			OperationalStatus: OperationalStatus("invalid_status"),  // Invalid: not in enum
			RegistrationDate:  timePtr(time.Now().AddDate(0, 0, 1)), // Invalid: future date
			Address:           "",                                   // Invalid: empty
			ContactPhone:      nil,                                  // Invalid: no contact methods
			ContactEmail:      nil,
		}

		errors := ValidateBusiness(business)
		assert.Equal(t, 8, len(errors))

		// Check that all expected errors are present
		errorFields := make(map[string]bool)
		for _, err := range errors {
			errorFields[err.Field] = true
		}

		assert.True(t, errorFields["tin"])
		assert.True(t, errorFields["registered_name"])
		assert.True(t, errorFields["trade_name"])
		assert.True(t, errorFields["business_type"])
		assert.True(t, errorFields["operational_status"])
		assert.True(t, errorFields["registration_date"])
		assert.True(t, errorFields["address"])
		assert.True(t, errorFields["contact"])
	})

	t.Run("business with valid optional fields missing", func(t *testing.T) {
		business := &Business{
			TIN:               stringPtr("1234567890"),
			RegisteredName:    "Addis Ababa Coffee Export PLC",
			TradeName:         nil, // Optional: can be nil
			BusinessType:      PrivateLimitedCompany,
			OperationalStatus: Active,
			RegistrationDate:  timePtr(time.Now().AddDate(-1, 0, 0)),
			Address:           "Bole Road, Addis Ababa, Ethiopia",
			ContactPhone:      stringPtr("+251911234567"),
			ContactEmail:      nil, // Optional: can be nil if phone is provided
		}

		errors := ValidateBusiness(business)
		assert.Empty(t, errors)
	})
}

func TestValidateBusinessRequiresTIN(t *testing.T) {
	b := &Business{RegisteredName: "X", BusinessType: Other, OperationalStatus: Unknown}

	errs := ValidateBusiness(b)

	assert.Contains(t, errs.Error(), "TIN is required")
}

func TestValidateStateTransition(t *testing.T) {
	t.Run("valid transitions", func(t *testing.T) {
		validTransitions := []struct {
			from OperationalStatus
			to   OperationalStatus
		}{
			{Active, Inactive},
			{Active, Suspended},
			{Active, Closed},
			{Inactive, Active},
			{Inactive, Closed},
			{Suspended, Active},
			{Suspended, Closed},
		}

		for _, transition := range validTransitions {
			err := ValidateStateTransition(transition.from, transition.to)
			assert.Nil(t, err, "should allow transition from %s to %s", transition.from, transition.to)
		}
	})

	t.Run("invalid transitions", func(t *testing.T) {
		invalidTransitions := []struct {
			from OperationalStatus
			to   OperationalStatus
		}{
			{Closed, Active},     // Cannot reopen closed business
			{Closed, Inactive},   // Cannot reopen closed business
			{Closed, Suspended},  // Cannot reopen closed business
			{Active, Active},     // Cannot transition to same state
			{Inactive, Inactive}, // Cannot transition to same state
		}

		for _, transition := range invalidTransitions {
			err := ValidateStateTransition(transition.from, transition.to)
			assert.NotNil(t, err, "should not allow transition from %s to %s", transition.from, transition.to)
		}
	})

	t.Run("invalid current status", func(t *testing.T) {
		err := ValidateStateTransition(OperationalStatus("invalid"), Active)
		assert.NotNil(t, err)
		assert.Contains(t, err.Error(), "invalid current status")
	})
}

func TestNormalizeBusiness(t *testing.T) {
	t.Run("normalizes business fields", func(t *testing.T) {
		business := &Business{
			TIN:            stringPtr("  1234567890  "),
			RegisteredName: "  Addis Ababa Coffee Export PLC  ",
			TradeName:      stringPtr("  AA Coffee  "),
			Address:        "  Bole Road, Addis Ababa, Ethiopia  ",
			ContactPhone:   stringPtr("  +251911234567  "),
			ContactEmail:   stringPtr("  contact@example.com  "),
		}

		NormalizeBusiness(business)

		require.NotNil(t, business.TIN)
		assert.Equal(t, "1234567890", *business.TIN)
		assert.Equal(t, "Addis Ababa Coffee Export PLC", business.RegisteredName)
		assert.Equal(t, "AA Coffee", *business.TradeName)
		assert.Equal(t, "Bole Road, Addis Ababa, Ethiopia", business.Address)
		assert.Equal(t, "+251911234567", *business.ContactPhone)
		assert.Equal(t, "contact@example.com", *business.ContactEmail)
	})

	t.Run("handles nil optional fields", func(t *testing.T) {
		business := &Business{
			TIN:            stringPtr("1234567890"),
			RegisteredName: "Addis Ababa Coffee Export PLC",
			TradeName:      nil,
			Address:        "Bole Road, Addis Ababa, Ethiopia",
			ContactPhone:   nil,
			ContactEmail:   nil,
		}

		NormalizeBusiness(business)

		require.NotNil(t, business.TIN)
		assert.Equal(t, "1234567890", *business.TIN)
		assert.Equal(t, "Addis Ababa Coffee Export PLC", business.RegisteredName)
		assert.Nil(t, business.TradeName)
		assert.Equal(t, "Bole Road, Addis Ababa, Ethiopia", business.Address)
		assert.Nil(t, business.ContactPhone)
		assert.Nil(t, business.ContactEmail)
	})
}

// timePtr returns a pointer to the given time.
func timePtr(t time.Time) *time.Time {
	return &t
}
