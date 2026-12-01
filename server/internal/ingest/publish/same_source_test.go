package publish

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestEthypRefreshesItsOwnAddress(t *testing.T) {
	p := setupPublisherConfig(t, "ethyp", Config{
		AutoLink:         0.90,
		Review:           0.70,
		RejectMemoryDays: 90,
		RefreshOwnFields: true,
	})

	first := directoryRecord("ey-own-1", "SELF REFRESH CO")
	first.Address = ingest.Address{Street: "OLD STREET", City: "Addis Ababa", Country: "Ethiopia"}
	created := publishRecord(t, p, first)
	require.True(t, created.Created)

	second := directoryRecord("ey-own-1", "SELF REFRESH CO")
	second.Address = ingest.Address{Street: "NEW STREET", City: "Addis Ababa", Country: "Ethiopia"}
	updated := publishRecord(t, p, second)
	require.Equal(t, created.BusinessID, updated.BusinessID)

	b := mustBusiness(t, created.BusinessID)
	assert.Contains(t, b.Address, "NEW STREET",
		"ethyp refreshes the fields it owns instead of queuing an equal-rank conflict")
}

func TestHulunemRefreshesItsOwnAddress(t *testing.T) {
	p := setupPublisherConfig(t, "hulunem", Config{
		AutoLink:         0.90,
		Review:           0.70,
		RejectMemoryDays: 90,
		RefreshOwnFields: true,
	})

	first := directoryRecord("hl-own-1", "SELF REFRESH CO")
	first.Address = ingest.Address{Street: "OLD STREET", City: "Addis Ababa", Country: "Ethiopia"}
	created := publishRecord(t, p, first)
	require.True(t, created.Created)

	second := directoryRecord("hl-own-1", "SELF REFRESH CO")
	second.Address = ingest.Address{Street: "NEW STREET", City: "Addis Ababa", Country: "Ethiopia"}
	updated := publishRecord(t, p, second)
	require.Equal(t, created.BusinessID, updated.BusinessID)

	b := mustBusiness(t, created.BusinessID)
	assert.Contains(t, b.Address, "NEW STREET",
		"hulunem refreshes the fields it owns instead of queuing an equal-rank conflict")
}

func TestShegerGebetaRefreshesItsOwnAddress(t *testing.T) {
	p := setupPublisherConfig(t, "shegergebeta", Config{
		AutoLink:         0.90,
		Review:           0.70,
		RejectMemoryDays: 90,
		RefreshOwnFields: true,
	})

	first := directoryRecord("sg-own-1", "SELF REFRESH CO")
	first.Address = ingest.Address{Street: "OLD STREET", City: "Addis Ababa", Country: "Ethiopia"}
	created := publishRecord(t, p, first)
	require.True(t, created.Created)

	second := directoryRecord("sg-own-1", "SELF REFRESH CO")
	second.Address = ingest.Address{Street: "NEW STREET", City: "Addis Ababa", Country: "Ethiopia"}
	updated := publishRecord(t, p, second)
	require.Equal(t, created.BusinessID, updated.BusinessID)

	b := mustBusiness(t, created.BusinessID)
	assert.Contains(t, b.Address, "NEW STREET",
		"shegergebeta refreshes the fields it owns instead of queuing an equal-rank conflict")
}

func TestSameSourceRepublishUpdatesOwnField(t *testing.T) {
	p := setupPublisherConfig(t, "etrade", Config{
		AutoLink:         0.90,
		Review:           0.70,
		RejectMemoryDays: 90,
		RefreshOwnFields: true,
	})

	first := etradeRecord("et-own-1", "ASSEFA DEMISSE WELDEMARIAM")
	first.TIN = "0036747459"
	first.Address = ingest.Address{
		Street:  "1440, 01, Bole",
		City:    "Addis Ababa",
		Region:  "Addis Ababa",
		Country: "Ethiopia",
	}
	created := publishRecord(t, p, first)
	require.True(t, created.Created)

	second := etradeRecord("et-own-1", "ASSEFA DEMISSE WELDEMARIAM")
	second.TIN = "0036747459"
	second.Address = ingest.Address{
		Street:  "1440, 02, Bole",
		City:    "Addis Ababa",
		Region:  "Addis Ababa",
		Country: "Ethiopia",
	}
	updated := publishRecord(t, p, second)
	require.Equal(t, created.BusinessID, updated.BusinessID)

	b := mustBusiness(t, created.BusinessID)
	assert.Equal(t, "1440, 02, Bole, Addis Ababa, Ethiopia", b.Address,
		"a source refreshes the fields it owns instead of queuing an equal-rank conflict")
}
