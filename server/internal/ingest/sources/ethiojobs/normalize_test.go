package ethiojobs

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"hubel/server/internal/ingest"
)

func TestNormalizePhones(t *testing.T) {
	got := normalizePhones([]string{"251114668027", "+251 911 432 784", "0116198020", "", "123"})
	assert.Equal(t, []ingest.Phone{
		{Kind: "office", Number: "+251114668027"},
		{Kind: "office", Number: "+251911432784"},
	}, got)
}

func TestNormalizeWebsite(t *testing.T) {
	cases := map[string]string{
		"www.rti.org/idg":        "https://www.rti.org/idg",
		"http://www.ecx.com.et/": "http://www.ecx.com.et/",
		"":                       "",
		"not a website":          "",
		"https://ethiojobs.net":  "",
	}
	for raw, want := range cases {
		assert.Equal(t, want, normalizeWebsite(raw), raw)
	}
}

func TestNormalizeEmailRejectsPortalAddress(t *testing.T) {
	_, ok := normalizeEmail("support@ethiojobs.net")
	assert.False(t, ok)
	email, ok := normalizeEmail("Person@Company.example")
	assert.True(t, ok)
	assert.Equal(t, "Person@Company.example", email)
}

func TestPortalPhoneExclusionIgnoresFormatting(t *testing.T) {
	got := normalizePhones([]string{
		"011 619 8020", "+251 11 619 8020", "251-11-619-8020", "+251911432784",
	})
	assert.Equal(t, []ingest.Phone{{Kind: "office", Number: "+251911432784"}}, got)
}
