package ethyp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	require.NoError(t, err, "read fixture %s", name)
	return body
}

func TestParseBrowseEmitsOneWorkPerPopulatedCategory(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindBrowse, URL: BaseURL + browsePath, Key: "browse"}, readFixture(t, "browse.html"))
	require.NoError(t, err)

	byKey := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		require.Equal(t, KindCategory, item.Kind)
		assert.NotContains(t, item.Key, "city:")
		byKey[item.Key] = item
	}
	assert.Len(t, byKey, 272)
	require.Contains(t, byKey, "cat:Hotels")
	assert.Equal(t, BaseURL+"/category/Hotels", byKey["cat:Hotels"].URL)
	assert.Equal(t, 1, byKey["cat:Hotels"].Depth)
	assert.NotContains(t, byKey, "cat:Churches", "zero-count categories are skipped")
}

func TestParseRejectsUnknownKind(t *testing.T) {
	_, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: "nope", URL: BaseURL}, nil)
	require.ErrorIs(t, err, ingest.ErrPermanent)
}
