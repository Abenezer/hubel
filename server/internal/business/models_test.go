package business

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBusinessJSONNullTINAndDate(t *testing.T) {
	b := Business{RegisteredName: "AARAN HOTEL", DataSource: "addisbiz"}

	raw, err := json.Marshal(b)
	require.NoError(t, err)

	assert.Contains(t, string(raw), `"tin":null`)
	assert.Contains(t, string(raw), `"registration_date":null`)
}

func TestBusinessJSONTINAndSourcesWhenSet(t *testing.T) {
	tin := "1234567890"

	b := Business{
		TIN:               &tin,
		RegisteredName:    "Addis Ababa Coffee Export PLC",
		BusinessType:      PrivateLimitedCompany,
		OperationalStatus: Active,
		DataSource:        "manual",
		Sources:           []string{"manual"},
	}

	raw, err := json.Marshal(b)
	require.NoError(t, err)

	assert.Contains(t, string(raw), `"tin":"1234567890"`)
	assert.Contains(t, string(raw), `"sources":["manual"]`)
}
