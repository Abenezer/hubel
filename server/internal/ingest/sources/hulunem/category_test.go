package hulunem

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestParseCategoryEmitsDetailsAndNextPages(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{
		Kind:  KindCategory,
		URL:   BaseURL + "/place/category/hotels/",
		Key:   "cat:hotels",
		Depth: 1,
	}, readFixture(t, "category_hotels.html"))
	require.NoError(t, err)

	details := map[string]ingest.WorkItem{}
	pages := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		switch item.Kind {
		case KindDetail:
			details[item.Key] = item
		case KindCategory:
			pages[item.Key] = item
		default:
			t.Fatalf("unexpected work kind %q", item.Kind)
		}
	}

	assert.Len(t, details, 3)
	require.Contains(t, details, "ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel")
	assert.Equal(t,
		BaseURL+"/place/ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel/",
		details["ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel"].URL)
	assert.Equal(t, 3, details["ethiopia/addis-ababa/addis-ababa/ethiopian-skylight-hotel"].Depth)

	require.Contains(t, pages, "cat:hotels:2")
	assert.Equal(t, 2, pages["cat:hotels:2"].Depth)
	require.Contains(t, pages, "cat:hotels:3")
	assert.NotContains(t, pages, "cat:hotels", "page 1 is not re-emitted")
}

func TestParseCategoryPageTwoContinuesPagination(t *testing.T) {
	a := NewWithBase(BaseURL)
	res, err := a.Parse(ingest.WorkItem{
		Kind:  KindCategory,
		URL:   BaseURL + "/place/category/hotels/page/2/",
		Key:   "cat:hotels:2",
		Depth: 2,
	}, readFixture(t, "category_hotels_page2.html"))
	require.NoError(t, err)

	keys := map[string]ingest.WorkItem{}
	for _, item := range res.Next {
		keys[item.Kind+":"+item.Key] = item
	}
	_, ok := keys["category:cat:hotels:3"]
	assert.True(t, ok)
	assert.NotContains(t, keys, "category:cat:hotels:2")
	assert.NotContains(t, keys, "category:cat:hotels:1")
	assert.Contains(t, keys, "detail:ethiopia/addis-ababa/addis-ababa/monarch-hotel")
}

func TestParseCategoryRejectsURLWithoutSlug(t *testing.T) {
	_, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{
		Kind: KindCategory,
		URL:  BaseURL + "/place/category/",
		Key:  "cat:",
	}, []byte("<html></html>"))
	require.ErrorIs(t, err, ingest.ErrPermanent)
}
