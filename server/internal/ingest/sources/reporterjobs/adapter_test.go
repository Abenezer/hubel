package reporterjobs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func TestSeedsSitemapIndex(t *testing.T) {
	seeds := New().Seeds()
	require.Len(t, seeds, 1)
	assert.Equal(t, KindSitemap, seeds[0].Kind)
	assert.Equal(t, SitemapIndexURL, seeds[0].URL)
	assert.Equal(t, "index", seeds[0].Key)
	assert.Equal(t, 0, seeds[0].Depth)
}

func TestAcceptsSitemapXMLAndDetailHTML(t *testing.T) {
	a := New()
	assert.True(t, a.Accepts(KindSitemap, "text/xml; charset=UTF-8"))
	assert.True(t, a.Accepts(KindSitemap, "application/xml"))
	assert.True(t, a.Accepts(KindDetail, "text/html; charset=UTF-8"))
	assert.False(t, a.Accepts(KindDetail, "text/xml"))
	assert.False(t, a.Accepts(KindSitemap, "text/html"))
}

func TestSitemapIndexKeepsEmployerSitemaps(t *testing.T) {
	body := []byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
      <sitemap><loc>https://www.ethiopianreporterjobs.com/employer-sitemap1.xml</loc></sitemap>
      <sitemap><loc>https://www.ethiopianreporterjobs.com/job-sitemap1.xml</loc></sitemap>
      <sitemap><loc>https://www.ethiopianreporterjobs.com/page-sitemap.xml</loc></sitemap>
    </sitemapindex>`)
	res, err := New().Parse(ingest.WorkItem{
		Kind: KindSitemap, URL: SitemapIndexURL, Key: "index", Depth: 0,
	}, body)
	require.NoError(t, err)
	require.Len(t, res.Next, 1)
	assert.Equal(t, "employer-sitemap1.xml", res.Next[0].Key)
	assert.Equal(t, KindSitemap, res.Next[0].Kind)
	assert.Equal(t, 1, res.Next[0].Depth)
	assert.Equal(t, "https://www.ethiopianreporterjobs.com/employer-sitemap1.xml", res.Next[0].URL)
}
