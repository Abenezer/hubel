package shegergebeta

import (
	"encoding/json"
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

func TestAdapterIdentity(t *testing.T) {
	a := New()
	assert.Equal(t, "shegergebeta", a.Name())
	seeds := a.Seeds()
	require.Len(t, seeds, len(placeTypes))
	for i, spec := range placeTypes {
		assert.Equal(t, KindIndex, seeds[i].Kind)
		assert.Equal(t, APIURL, seeds[i].URL)
		assert.Equal(t, indexKey(spec.Type, 0), seeds[i].Key)
		assert.Equal(t, 0, seeds[i].Depth)
	}
}

func TestParseRejectsUnknownKind(t *testing.T) {
	_, err := New().Parse(ingest.WorkItem{Kind: "nope", URL: APIURL}, nil)
	require.ErrorIs(t, err, ingest.ErrPermanent)
}

func TestAcceptsJSONOnly(t *testing.T) {
	a := New()
	for _, kind := range []string{KindIndex, KindDetail} {
		assert.True(t, a.Accepts(kind, "application/json; charset=utf-8"), kind)
		assert.False(t, a.Accepts(kind, "text/html"), kind)
	}
	assert.False(t, a.Accepts("nope", "application/json"))
}

func TestRequestBuildsGraphQLPosts(t *testing.T) {
	a := NewWithBases(BaseURL, APIURL)

	req, err := a.Request(ingest.WorkItem{Kind: KindIndex, Key: "list:RESTAURANTS:0"})
	require.NoError(t, err)
	assert.Equal(t, "POST", req.Method)
	assert.Equal(t, APIURL, req.URL)
	assert.Equal(t, "application/json", req.ContentType)
	var index graphQLRequest
	require.NoError(t, json.Unmarshal(req.Body, &index))
	assert.Contains(t, index.Query, "query Places")
	assert.Equal(t, "RESTAURANTS", index.Variables["type"])
	assert.EqualValues(t, discoveryPageSize, index.Variables["limit"])
	assert.EqualValues(t, 0, index.Variables["offset"])

	req, err = a.Request(ingest.WorkItem{Kind: KindDetail, Key: "8784"})
	require.NoError(t, err)
	var detail graphQLRequest
	require.NoError(t, json.Unmarshal(req.Body, &detail))
	assert.Contains(t, detail.Query, "placesByPk")
	assert.EqualValues(t, 8784, detail.Variables["id"])
}

func TestRequestRejectsBadKeys(t *testing.T) {
	a := New()
	for _, item := range []ingest.WorkItem{
		{Kind: KindIndex, Key: "list:NOPE:0"},
		{Kind: KindIndex, Key: "list:RESTAURANTS:x"},
		{Kind: KindDetail, Key: "not-a-number"},
		{Kind: "nope", Key: "x"},
	} {
		_, err := a.Request(item)
		require.ErrorIs(t, err, ingest.ErrPermanent, "%+v", item)
	}
}

func TestIndexKeyRoundTrip(t *testing.T) {
	for _, typ := range []string{"RESTAURANTS", "CAFES", "HOTELS", "CATERINGS"} {
		key := indexKey(typ, 200)
		gotType, offset, ok := parseIndexKey(key)
		require.True(t, ok)
		assert.Equal(t, typ, gotType)
		assert.Equal(t, 200, offset)
	}
	_, _, ok := parseIndexKey("list:restaurants:0")
	assert.False(t, ok, "type matching is case-sensitive")
}

func TestDetailURLUsesPublicPath(t *testing.T) {
	a := NewWithBases("https://example.test", "https://api.test/graphql")
	assert.Equal(t, "https://example.test/restaurants/42", a.detailURL(placeTypes[0], 42))
	assert.Equal(t, "https://example.test/cafes/42", a.detailURL(placeTypes[1], 42))
}
