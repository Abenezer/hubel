package ethiojobs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestSeedsCompaniesSitemap(t *testing.T) {
	seeds := New().Seeds()
	require.Len(t, seeds, 1)
	assert.Equal(t, KindSitemap, seeds[0].Kind)
	assert.Equal(t, BaseURL+sitemapCompaniesPath, seeds[0].URL)
	assert.Equal(t, "index", seeds[0].Key)
	assert.Equal(t, 0, seeds[0].Depth)
}

func TestAcceptsSitemapXMLAndDetailHTML(t *testing.T) {
	a := New()
	assert.True(t, a.Accepts(KindSitemap, "application/xml; charset=UTF-8"))
	assert.True(t, a.Accepts(KindSitemap, "text/xml"))
	assert.True(t, a.Accepts(KindDetail, "text/html; charset=utf-8"))
	assert.False(t, a.Accepts(KindDetail, "application/xml"))
	assert.False(t, a.Accepts(KindSitemap, "text/html"))
}

func TestParseRejectsUnknownKind(t *testing.T) {
	_, err := New().Parse(ingest.WorkItem{Kind: "mystery"}, nil)
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrPermanent)
}
