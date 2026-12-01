package hulunem

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestParseIndexEmitsRootCategories(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindIndex, URL: BaseURL + categoriesPath, Key: "categories"}, readFixture(t, "index.html"))
	require.NoError(t, err)

	byKey := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		require.Equal(t, KindCategory, item.Kind)
		byKey[item.Key] = item
	}
	assert.Len(t, byKey, 5)
	require.Contains(t, byKey, "cat:hotels")
	assert.Equal(t, BaseURL+"/place/category/hotels/", byKey["cat:hotels"].URL)
	assert.Equal(t, 1, byKey["cat:hotels"].Depth)

	assert.NotContains(t, byKey, "cat:hotels:2", "pagination is not a category root")
	for key := range byKey {
		assert.NotContains(t, key, "ethiopia", "city-filtered categories are not roots")
	}
}
