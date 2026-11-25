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

func TestDetailJSONShape(t *testing.T) {
	tin := "0036747459"
	nameEN := "ASSEFA DEMISSE"

	d := Detail{
		Business: Business{
			TIN:            &tin,
			RegisteredName: "ASSEFA",
			DataSource:     "etrade",
		},
		ClaimState: ClaimUnclaimed,
		Licenses: []BusinessLicense{{
			LicenseNumber: "AACATB/14/673/43371532/2018",
			Status:        1,
		}},
		Managers: []Manager{{NameEN: &nameEN}},
	}

	raw, err := json.Marshal(d)
	require.NoError(t, err)

	// Business fields are embedded and flattened next to the registry detail.
	assert.Contains(t, string(raw), `"registered_name":"ASSEFA"`)
	assert.Contains(t, string(raw), `"claim_state":"unclaimed"`)
	assert.Contains(t, string(raw), `"licenses":[{`)
	assert.Contains(t, string(raw), `"managers":[{`)
	assert.Contains(t, string(raw), `"name_en":"ASSEFA DEMISSE"`)
	assert.NotContains(t, string(raw), `"Business":{`)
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
