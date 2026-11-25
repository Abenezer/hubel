package addisbiz

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"hubel/server/internal/ingest"
)

func TestNormalizePhones(t *testing.T) {
	got := normalizePhones([]ingest.Phone{
		{Kind: "Mobile", Number: "+251915741674"},
		{Kind: "Telephone", Number: "+251116392240"},
		{Kind: "Fax", Number: "+251116392240"},
		{Kind: "Mobile", Number: "0915741674"}, // duplicate mobile by last nine
		{Kind: "Office", Number: "12345"},      // too few digits
		{Kind: "Mobile", Number: "+25111433..."},
	})

	assert.Equal(t, []ingest.Phone{
		{Kind: "mobile", Number: "+251915741674"},
		{Kind: "office", Number: "+251116392240"},
		{Kind: "fax", Number: "+251116392240"},
	}, got)
}

func TestAddressDeduplicatesRepeatedParts(t *testing.T) {
	tests := []struct {
		name string
		in   ingest.Address
		want string
	}{
		{
			name: "duplicate city and region",
			in:   ingest.Address{City: "Addis Ababa", Region: "Addis Ababa", Country: "Ethiopia"},
			want: "Addis Ababa, Ethiopia",
		},
		{
			name: "empty parts and whitespace",
			in:   ingest.Address{City: "  Addis   Ababa ", Country: " Ethiopia "},
			want: "Addis Ababa, Ethiopia",
		},
		{
			name: "only non-consecutive duplicates are kept",
			in:   ingest.Address{City: "A", Region: "B", Country: "A"},
			want: "A, B, A",
		},
		{
			name: "empty",
			in:   ingest.Address{},
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, normalizeAddress(tc.in))
		})
	}
}

func TestWebsiteRejectsJavascriptAndMailto(t *testing.T) {
	tests := []struct {
		raw  string
		want string
	}{
		{"https://example.com/path", "https://example.com/path"},
		{"http://example.com", "http://example.com"},
		{"  https://example.com  ", "https://example.com"},
		{"javascript:alert(1)", ""},
		{"mailto:info@example.com", ""},
		{"example.com", ""},
		{"https://", ""},
		{"", ""},
	}

	for _, tc := range tests {
		assert.Equal(t, tc.want, normalizeWebsite(tc.raw), "input %q", tc.raw)
	}
}
