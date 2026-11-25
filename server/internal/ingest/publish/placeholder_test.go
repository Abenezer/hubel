package publish

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaceholderDoesNotOverwriteConcreteValue(t *testing.T) {
	p := setupPublisher(t, "etrade")

	businessID := insertBusinessRaw(t, "manual", "MANUAL BUSINESS", "manual business", "0012345678", "", false)
	_, err := testPool.Exec(context.Background(), `
		UPDATE businesses SET business_type = 'private_limited_company', operational_status = 'active'
		WHERE id = $1`, businessID)
	require.NoError(t, err)
	insertBusinessSourceRaw(t, businessID, "manual", 30, "manual")

	rec := etradeRecord("et-placeholder-1", "MANUAL BUSINESS PLC")
	rec.TIN = "0012345678"
	rec.Extras = map[string]any{
		"business_type":      "other",
		"operational_status": "unknown",
	}
	res := publishRecord(t, p, rec)
	require.True(t, res.Linked)

	b := mustBusiness(t, businessID)
	assert.Equal(t, "private_limited_company", b.BusinessType,
		"a registry row with an unmapped legal code must not erase a concrete type")
	assert.Equal(t, "active", b.OperationalStatus,
		"no licence data is not evidence that a known-active business is unknown")
}
