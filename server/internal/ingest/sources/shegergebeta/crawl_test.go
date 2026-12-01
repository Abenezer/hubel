package shegergebeta

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/fetch"
	"hubel/server/internal/ingest/pagecrawl"
)

func crawlIDs(typ string) []int64 {
	switch typ {
	case "RESTAURANTS":
		return []int64{1001, 1002}
	case "CAFES":
		return []int64{2001}
	case "HOTELS":
		return []int64{3001}
	case "CATERINGS":
		return []int64{4001}
	default:
		return nil
	}
}

func crawlTypeForID(id int64) string {
	switch id {
	case 2001:
		return "CAFES"
	case 3001:
		return "HOTELS"
	case 4001:
		return "CATERINGS"
	default:
		return "RESTAURANTS"
	}
}

func TestDryRunDiscoversAndReadsEveryPlace(t *testing.T) {
	var mu sync.Mutex
	posts := make(map[string]int)
	var nonPost []string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, "User-agent: *\nAllow: /\n")
			return
		}
		if r.URL.Path != "/v1/graphql" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost {
			mu.Lock()
			nonPost = append(nonPost, r.Method+" "+r.URL.Path)
			mu.Unlock()
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if strings.Contains(string(body), "query Places") {
			var req graphQLRequest
			require.NoError(t, json.Unmarshal(body, &req))
			typ, _ := req.Variables["type"].(string)
			mu.Lock()
			posts["index:"+typ]++
			mu.Unlock()

			places := make([]map[string]any, 0)
			for _, id := range crawlIDs(typ) {
				places = append(places, map[string]any{"id": id, "type": typ})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"places": places},
			})
			return
		}

		var req graphQLRequest
		require.NoError(t, json.Unmarshal(body, &req))
		id, ok := req.Variables["id"].(float64)
		require.True(t, ok)
		mu.Lock()
		posts[fmt.Sprintf("detail:%d", int64(id))]++
		mu.Unlock()

		typ := crawlTypeForID(int64(id))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{"placesByPk": map[string]any{
				"id":                 int64(id),
				"name":               fmt.Sprintf("Place %d", int64(id)),
				"type":               typ,
				"status":             "ACTIVE",
				"description":        "A place worth visiting.",
				"contactEmail":       "hello@example.com",
				"contactPhoneNumber": "912345678",
				"contactWebsite":     "https://example.com",
				"category":           map[string]any{"title": "Addis & Around"},
				"placeType":          map[string]any{"value": "Restaurants"},
				"light_logo":         map[string]any{"url": "https://cdn.example/logo.png"},
				"placeLocations": []map[string]any{{
					"title":          "1 Test Street",
					"isMainLocation": true,
					"location":       map[string]any{"coordinates": []float64{9.0, 38.0}},
					"area":           map[string]any{"name": "Bole", "address": "Addis Ababa"},
					"city":           map[string]any{"name": "Addis Ababa"},
				}},
				"placeAmbiances":          []any{},
				"placeAmenities":          []any{},
				"placeTags":               []any{},
				"placeSocialMedias":       []any{},
				"open_hours":              []any{},
				"placeMedias":             []any{},
				"place_aggregate_summary": nil,
				"placeReviewsAggregate":   nil,
			}},
		})
	}))
	defer server.Close()

	fetcher := fetch.New(fetch.Config{
		UserAgent:   "HubelBot/test",
		MinInterval: time.Millisecond,
		MaxAttempts: 1,
	})

	var out bytes.Buffer
	src := pagecrawl.New(NewWithBases(server.URL, server.URL+"/v1/graphql"), nil, pagecrawl.Options{
		DryRun:      true,
		MaxDetails:  20,
		MaxRequests: 30,
		Out:         &out,
	})
	deps := ingest.Deps{
		Fetch:  fetcher,
		Log:    zerolog.Nop(),
		Config: ingest.Config{MaxDepth: 6},
	}

	require.NoError(t, src.Run(context.Background(), deps))

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 5, "one record per discovered place")

	names := make([]string, 0, len(lines))
	for _, line := range lines {
		var rec ingest.Record
		require.NoError(t, json.Unmarshal([]byte(line), &rec))
		names = append(names, rec.Name)
		assert.Equal(t, "1 Test Street", rec.Address.Street)
	}
	assert.ElementsMatch(t, []string{"Place 1001", "Place 1002", "Place 2001", "Place 3001", "Place 4001"}, names)

	assert.Empty(t, nonPost, "every API call must be a POST")
	for _, key := range []string{"index:RESTAURANTS", "index:CAFES", "index:HOTELS", "index:CATERINGS"} {
		assert.Equal(t, 1, posts[key], key)
	}
	for _, id := range []int64{1001, 1002, 2001, 3001, 4001} {
		assert.Equal(t, 1, posts[fmt.Sprintf("detail:%d", id)], "detail %d", id)
	}
}
