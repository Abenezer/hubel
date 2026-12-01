package ethyp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestParseCategoryEmitsDetailsAndNextPages(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindCategory, URL: BaseURL + "/category/Hotels", Key: "cat:Hotels"}, readFixture(t, "category_hotels.html"))
	require.NoError(t, err)

	details := 0
	keys := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		keys[item.Kind+":"+item.Key] = item
		if item.Kind == KindDetail {
			details++
			assert.Regexp(t, `^[0-9]+$`, item.Key)
		}
		assert.NotContains(t, item.URL, "city:")
	}
	assert.Equal(t, 20, details)
	require.Contains(t, keys, "detail:365904")
	assert.Equal(t, BaseURL+"/company/365904/Kalema_Hotel", keys["detail:365904"].URL)
	assert.Equal(t, 3, keys["detail:365904"].Depth)
	require.Contains(t, keys, "category:cat:Hotels:2")
	assert.NotContains(t, keys, "category:cat:Hotels", "page 1 is not re-emitted")
}

func TestParseCategoryPageTwoContinuesPagination(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{Kind: KindCategory, URL: BaseURL + "/category/Hotels/2", Key: "cat:Hotels:2"}, readFixture(t, "category_hotels_page2.html"))
	require.NoError(t, err)
	keys := map[string]bool{}
	for _, item := range res.Next {
		keys[item.Kind+":"+item.Key] = true
	}
	assert.True(t, keys["category:cat:Hotels:3"])
	assert.False(t, keys["category:cat:Hotels:2"])
	assert.False(t, keys["category:cat:Hotels:1"], "page 1 is discovered from browse")
}
