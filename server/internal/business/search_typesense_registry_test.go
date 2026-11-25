package business

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/typesense/typesense-go/typesense"
)

func TestIndexIncludesRegistryFields(t *testing.T) {
	var body []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"ok"}`))
	}))
	t.Cleanup(server.Close)

	client := typesense.NewClient(
		typesense.WithServer(server.URL),
		typesense.WithAPIKey("test-key"),
	)
	searcher := NewTypesenseSearcher(client, "businesses")

	nameAm := "አሰፋ ደምሴ ወልደማርያም"
	b := &Business{
		ID:                uuid.New(),
		RegisteredName:    "ASSEFA DEMISSE WELDEMARIAM",
		BusinessType:      SoleProprietorship,
		OperationalStatus: Active,
		DataSource:        "etrade",
		Sources:           []string{"addisbiz", "etrade"},
		RegisteredNameAm:  &nameAm,
	}

	require.NoError(t, searcher.Index(context.Background(), b))

	var doc map[string]any
	require.NoError(t, json.Unmarshal(body, &doc))
	require.Equal(t, "ASSEFA DEMISSE WELDEMARIAM", doc["registered_name"])
	require.Equal(t, nameAm, doc["registered_name_am"])
	require.Equal(t, "etrade", doc["data_source"])
	require.Equal(t, []any{"addisbiz", "etrade"}, doc["sources"])
}
