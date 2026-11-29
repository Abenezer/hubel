package reporterjobs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func workKeys(items []ingest.WorkItem) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	return keys
}

func TestEmployerSitemapKeepsCompanyURLs(t *testing.T) {
	body := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
      <url><loc>https://www.ethiopianreporterjobs.com/company/130270-2000-habesha-cultural-restaurant/</loc></url>
      <url><loc>https://www.ethiopianreporterjobs.com/company/3my-dg-the-stardust-buzz/</loc></url>
      <url><loc>https://www.ethiopianreporterjobs.com/job/123/</loc></url>
      <url><loc>https://elsewhere.example/company/nope/</loc></url>
    </urlset>`)
	res, err := New().Parse(ingest.WorkItem{
		Kind:  KindSitemap,
		URL:   BaseURL + "/employer-sitemap1.xml",
		Key:   "employer-sitemap1.xml",
		Depth: 1,
	}, body)
	require.NoError(t, err)
	require.Len(t, res.Next, 2)
	assert.Equal(t, []string{
		"130270-2000-habesha-cultural-restaurant",
		"3my-dg-the-stardust-buzz",
	}, workKeys(res.Next))
	assert.Equal(t, KindDetail, res.Next[0].Kind)
	assert.Equal(t, 2, res.Next[0].Depth)
	assert.Equal(t, "https://www.ethiopianreporterjobs.com/company/130270-2000-habesha-cultural-restaurant/", res.Next[0].URL)
}

func TestEmployerSitemapDedupesCompanySlugs(t *testing.T) {
	body := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
      <url><loc>https://www.ethiopianreporterjobs.com/company/same-slug/</loc></url>
      <url><loc>https://www.ethiopianreporterjobs.com/company/same-slug/</loc></url>
      <url><loc>https://www.ethiopianreporterjobs.com/company/other-slug</loc></url>
    </urlset>`)
	res, err := New().Parse(ingest.WorkItem{
		Kind: KindSitemap, URL: BaseURL + "/employer-sitemap1.xml", Key: "employer-sitemap1.xml", Depth: 1,
	}, body)
	require.NoError(t, err)
	assert.Equal(t, []string{"same-slug", "other-slug"}, workKeys(res.Next))
}

func TestSitemapRejectsMalformedXML(t *testing.T) {
	_, err := New().Parse(ingest.WorkItem{
		Kind: KindSitemap, URL: SitemapIndexURL, Key: "index", Depth: 0,
	}, []byte(`<sitemapindex><sitemap>`))
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrPermanent)
}

func TestCompanySlug(t *testing.T) {
	a := New()
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"https://www.ethiopianreporterjobs.com/company/68218-bunna-bank/", "68218-bunna-bank", true},
		{"https://www.ethiopianreporterjobs.com/company/68218-bunna-bank", "68218-bunna-bank", true},
		{"https://ethiopianreporterjobs.com/company/3my-dg-the-stardust-buzz/", "3my-dg-the-stardust-buzz", true},
		{"https://elsewhere.example/company/nope/", "", false},
		{"https://www.ethiopianreporterjobs.com/job/123/", "", false},
		{"https://www.ethiopianreporterjobs.com/company/a/b/", "", false},
		{"https://www.ethiopianreporterjobs.com/company/", "", false},
		{"https://www.ethiopianreporterjobs.com/company/nope/?ref=1", "", false},
		{"https://www.ethiopianreporterjobs.com/company/nope/#top", "", false},
		{"ftp://www.ethiopianreporterjobs.com/company/nope/", "", false},
	}
	for _, c := range cases {
		got, ok := a.companySlug(c.raw)
		assert.Equal(t, c.ok, ok, c.raw)
		assert.Equal(t, c.want, got, c.raw)
	}
}
