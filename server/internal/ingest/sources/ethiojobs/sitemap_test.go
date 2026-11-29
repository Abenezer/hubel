package ethiojobs

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func keysOf(items []ingest.WorkItem) []string {
	keys := make([]string, 0, len(items))
	for _, item := range items {
		keys = append(keys, item.Key)
	}
	return keys
}

func TestSitemapKeepsCompanyURLs(t *testing.T) {
	body := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
	  <url><loc>https://ethiojobs.net/companies/rti-international</loc></url>
	  <url><loc>https://ethiojobs.net/companies/zoa</loc></url>
	  <url><loc>https://ethiojobs.net/jobs/abc</loc></url>
	  <url><loc>https://elsewhere.example/companies/nope</loc></url>
	</urlset>`)
	res, err := New().Parse(ingest.WorkItem{Kind: KindSitemap, URL: BaseURL + sitemapCompaniesPath, Key: "index", Depth: 0}, body)
	require.NoError(t, err)
	require.Len(t, res.Next, 2)
	assert.Equal(t, []string{"rti-international", "zoa"}, keysOf(res.Next))
	assert.Equal(t, KindDetail, res.Next[0].Kind)
	assert.Equal(t, 1, res.Next[0].Depth)
	assert.Equal(t, "https://ethiojobs.net/companies/rti-international", res.Next[0].URL)
}

func TestSitemapIndexAlsoAccepted(t *testing.T) {
	// The site may split the flat urlset later; the parser must still work.
	body := []byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
	  <sitemap><loc>https://ethiojobs.net/sitemap-companies-1.xml</loc></sitemap>
	</sitemapindex>`)
	res, err := New().Parse(ingest.WorkItem{Kind: KindSitemap, URL: BaseURL + sitemapCompaniesPath, Key: "index", Depth: 0}, body)
	require.NoError(t, err)
	require.Len(t, res.Next, 1)
	assert.Equal(t, KindSitemap, res.Next[0].Kind)
	assert.Equal(t, "sitemap-companies-1.xml", res.Next[0].Key)
	assert.Equal(t, 1, res.Next[0].Depth)
}

func TestCompanySlug(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"https://ethiojobs.net/companies/rti-international", "rti-international", true},
		{"https://ethiojobs.net/companies/zoa/", "zoa", true},
		{"https://www.ethiojobs.net/companies/zoa", "zoa", true},
		{"https://ethiojobs.net/companies/", "", false},
		{"https://ethiojobs.net/companies/a/b", "", false},
		{"https://ethiojobs.net/companies/a?page=2", "", false},
		{"https://ethiojobs.net/jobs/abc", "", false},
		{"https://elsewhere.example/companies/a", "", false},
		{"ftp://ethiojobs.net/companies/a", "", false},
	}
	for _, c := range cases {
		got, ok := New().companySlug(c.raw)
		assert.Equal(t, c.ok, ok, c.raw)
		assert.Equal(t, c.want, got, c.raw)
	}
}

func TestSitemapMalformedIsPermanent(t *testing.T) {
	_, err := New().Parse(ingest.WorkItem{Kind: KindSitemap, URL: BaseURL, Key: "index"}, []byte(`<urlset><url>`))
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrPermanent)
}
