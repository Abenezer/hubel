package hulunem

import (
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
	assert.Equal(t, "hulunem", a.Name())
	seeds := a.Seeds()
	require.Len(t, seeds, 1)
	assert.Equal(t, KindIndex, seeds[0].Kind)
	assert.Equal(t, BaseURL+categoriesPath, seeds[0].URL)
	assert.Equal(t, 0, seeds[0].Depth)
}

func TestParseRejectsUnknownKind(t *testing.T) {
	_, err := NewWithBase(BaseURL).Parse(ingest.WorkItem{Kind: "nope", URL: BaseURL}, nil)
	require.ErrorIs(t, err, ingest.ErrPermanent)
}

func TestAcceptsHTMLOnly(t *testing.T) {
	a := New()
	for _, kind := range []string{KindIndex, KindCategory, KindDetail} {
		assert.True(t, a.Accepts(kind, "text/html; charset=UTF-8"), kind)
		assert.False(t, a.Accepts(kind, "application/json"), kind)
	}
	assert.False(t, a.Accepts("nope", "text/html"))
}
