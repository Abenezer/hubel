package shegergebeta

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func indexBody(t *testing.T, ids ...int64) []byte {
	t.Helper()
	places := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		places = append(places, map[string]any{"id": id, "type": "RESTAURANTS"})
	}
	body, err := json.Marshal(map[string]any{
		"data": map[string]any{"places": places},
	})
	require.NoError(t, err)
	return body
}

func TestParseIndexEmitsDetailWork(t *testing.T) {
	a := NewWithBases("https://example.test", "https://api.test/graphql")
	item := ingest.WorkItem{Kind: KindIndex, Key: "list:RESTAURANTS:0", Depth: 0}

	result, err := a.Parse(item, indexBody(t, 11, 12, 11))
	require.NoError(t, err)
	require.Len(t, result.Next, 2, "duplicate ids are dropped")
	assert.Equal(t, KindDetail, result.Next[0].Kind)
	assert.Equal(t, "11", result.Next[0].Key)
	assert.Equal(t, "https://example.test/restaurants/11", result.Next[0].URL)
	assert.Equal(t, 1, result.Next[0].Depth)
	assert.Nil(t, result.Record)
}

func TestParseIndexRequestsNextPageWhileFull(t *testing.T) {
	a := New()
	ids := make([]int64, discoveryPageSize)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	item := ingest.WorkItem{Kind: KindIndex, Key: "list:CAFES:200", Depth: 0}

	result, err := a.Parse(item, indexBody(t, ids...))
	require.NoError(t, err)
	require.Len(t, result.Next, discoveryPageSize+1)
	last := result.Next[len(result.Next)-1]
	assert.Equal(t, KindIndex, last.Kind)
	assert.Equal(t, indexKey("CAFES", 300), last.Key)
	assert.Equal(t, 0, last.Depth)
}

func TestParseIndexStopsOnShortPage(t *testing.T) {
	a := New()
	result, err := a.Parse(
		ingest.WorkItem{Kind: KindIndex, Key: "list:HOTELS:0"},
		indexBody(t, 1),
	)
	require.NoError(t, err)
	require.Len(t, result.Next, 1)
	assert.Equal(t, KindDetail, result.Next[0].Kind)
}

func TestParseIndexReportsGraphQLErrors(t *testing.T) {
	a := New()
	body := []byte(`{"errors":[{"message":"bad query"}]}`)
	_, err := a.Parse(ingest.WorkItem{Kind: KindIndex, Key: "list:RESTAURANTS:0"}, body)
	require.Error(t, err)
	assert.ErrorIs(t, err, ingest.ErrPermanent)
	assert.Contains(t, err.Error(), "bad query")
}

func TestParseIndexRejectsBadPayload(t *testing.T) {
	a := New()
	_, err := a.Parse(ingest.WorkItem{Kind: KindIndex, Key: "list:RESTAURANTS:0"}, []byte("{"))
	require.ErrorIs(t, err, ingest.ErrPermanent)

	_, err = a.Parse(ingest.WorkItem{Kind: KindIndex, Key: "bad"}, indexBody(t, 1))
	require.ErrorIs(t, err, ingest.ErrPermanent)
	assert.Contains(t, fmt.Sprint(err), "index key")
}
