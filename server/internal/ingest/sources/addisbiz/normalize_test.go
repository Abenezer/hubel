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

func TestSplitPhoneValues(t *testing.T) {
	got := splitPhoneValues([]string{
		"+251 11 439 6378; +251 11 439 6379",
		"+251 91 123 4567, +251 91 123 4568",
		"+251 11 111 1111\n+251 11 111 1112",
		"+251 11 222 2222 / +251 11 222 2223",
		"+251 11 333 3333/34",
	})

	assert.Equal(t, []string{
		"+251 11 439 6378",
		"+251 11 439 6379",
		"+251 91 123 4567",
		"+251 91 123 4568",
		"+251 11 111 1111",
		"+251 11 111 1112",
		"+251 11 222 2222",
		"+251 11 222 2223",
		"+251 11 333 3333",
		"34",
	}, got)
}

func TestPublishedTextDecodesEntitiesOnce(t *testing.T) {
	assert.Equal(t, "Meric Media & Digitals", publishedText("Meric Media &amp; Digitals"))
	assert.Equal(t, "Meric Media &amp; Digitals", publishedText("Meric Media &amp;amp; Digitals"),
		"only one entity layer is decoded")
	assert.Equal(t, "A B", publishedText("  A   B  "))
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
