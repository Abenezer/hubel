package publish

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"hubel/server/internal/ingest"
)

func TestJoinAddressIncludesStreet(t *testing.T) {
	got := joinAddress(ingest.Address{
		Street:  "1440, 01, Bole",
		City:    "Addis Ababa",
		Region:  "Addis Ababa",
		Country: "Ethiopia",
	})

	assert.Equal(t, "1440, 01, Bole, Addis Ababa, Ethiopia", got,
		"the registry street line must survive, and duplicate locality parts still collapse")
}

func TestJoinAddressWithoutStreetIsUnchanged(t *testing.T) {
	got := joinAddress(ingest.Address{City: "Addis Ababa", Region: "Addis Ababa", Country: "Ethiopia"})
	assert.Equal(t, "Addis Ababa, Ethiopia", got)
}
