package identity

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizePhone(t *testing.T) {
	tests := []struct {
		name  string
		input string
		e164  string
		last9 string
	}{
		{name: "international with spaces", input: "+251 91 574 1674", e164: "+251915741674", last9: "915741674"},
		{name: "00251 prefix", input: "00251915741674", e164: "+251915741674", last9: "915741674"},
		{name: "leading zero", input: "0915741674", e164: "+251915741674", last9: "915741674"},
		{name: "251 prefix", input: "251915741674", e164: "+251915741674", last9: "915741674"},
		{name: "bare national number", input: "915741674", e164: "+251915741674", last9: "915741674"},
		{name: "landline with separators", input: "+251-11-433-0000", e164: "+251114330000", last9: "114330000"},
		{name: "zero after country code", input: "+251 091 574 1674", e164: "+251915741674", last9: "915741674"},
		{name: "not an Ethiopian number", input: "12345", e164: "12345", last9: "12345"},
		{name: "foreign number", input: "+14155552671", e164: "+14155552671", last9: "155552671"},
		{name: "empty", input: "", e164: "", last9: ""},
		{name: "letters only", input: "call us", e164: "", last9: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e164, last9 := NormalizePhone(tt.input)
			assert.Equal(t, tt.e164, e164)
			assert.Equal(t, tt.last9, last9)
		})
	}
}

func TestNormalizeName(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "case and whitespace", input: "  ABAY   MINCH LODGE PLC ", want: "abay minch lodge"},
		{name: "punctuated suffix", input: "Abay Minch Lodge P.L.C.", want: "abay minch lodge"},
		{name: "long suffix", input: "Abay Minch Lodge Private Limited Company", want: "abay minch lodge"},
		{name: "share company", input: "Abay Share Company", want: "abay"},
		{name: "s c suffix", input: "Abay S.C.", want: "abay"},
		{name: "amharic suffix", input: "ኃ/የተ/የግ/ማ አበበ", want: "አበበ"},
		{name: "punctuation becomes space", input: "A&B Trading", want: "a b trading"},
		{name: "generic tokens retained", input: "Addis Hotel", want: "addis hotel"},
		{name: "case folding", input: "Straße", want: "strasse"},
		{name: "mixed scripts", input: "አበበ & Sons PLC", want: "አበበ sons"},
		{name: "empty", input: "   ", want: ""},
		{name: "suffix only", input: "PLC", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeName(tt.input))
		})
	}
}

func TestNormalizeDomain(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{name: "scheme www path query", input: "https://WWW.Example.COM/path?utm=1", want: "example.com"},
		{name: "bare domain", input: "example.com", want: "example.com"},
		{name: "port", input: "http://www.example.com:8080/x", want: "example.com"},
		{name: "trailing dot", input: "WWW.Example.COM.", want: "example.com"},
		{name: "not a url", input: "not a url", want: ""},
		{name: "no dot", input: "localhost", want: ""},
		{name: "empty", input: "", want: ""},
		{name: "javascript scheme", input: "javascript:alert(1)", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, NormalizeDomain(tt.input))
		})
	}
}

func TestTruncatedPhoneIsNotPromoted(t *testing.T) {
	for _, input := range []string{"+25111433...", "+25111433…", "0911..."} {
		e164, last9 := NormalizePhone(input)
		assert.Empty(t, e164, "truncated input %q", input)
		assert.Empty(t, last9, "truncated input %q", input)
	}
}
