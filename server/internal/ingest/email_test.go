package ingest

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeEmail(t *testing.T) {
	cases := []struct {
		raw, want string
		ok        bool
	}{
		{"info@example.com", "info@example.com", true},
		{"mailto:info@example.com", "info@example.com", true},
		{"mailto:info@example.com?subject=Hello", "info@example.com", true},
		{"  info@example.com  ", "info@example.com", true},
		{"Info: info@example.com", "", false},
		{"not-an-email", "", false},
		{"info@localhost", "", false},
	}
	for _, c := range cases {
		got, ok := NormalizeEmail(c.raw)
		assert.Equal(t, c.ok, ok, c.raw)
		assert.Equal(t, c.want, got, c.raw)
	}
}

func TestIsPlaceholderEmail(t *testing.T) {
	assert.True(t, IsPlaceholderEmail("no-reply@domain.com"))
	assert.True(t, IsPlaceholderEmail("email@example.com"))
	assert.False(t, IsPlaceholderEmail("info@bunnabanksc.com"))
}
