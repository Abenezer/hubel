package ingest

import (
	"net/mail"
	"strings"
)

// NormalizeEmail returns a single bare email address from a published value.
// It accepts a surrounding mailto: prefix and drops a mailto query string. A
// value with a display name, no domain dot, or invalid syntax is rejected: the
// caller keeps only addresses the source actually published.
func NormalizeEmail(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if len(raw) >= len("mailto:") && strings.EqualFold(raw[:len("mailto:")], "mailto:") {
		raw = raw[len("mailto:"):]
	}
	if index := strings.IndexByte(raw, '?'); index >= 0 {
		raw = raw[:index]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}

	address, err := mail.ParseAddress(raw)
	if err != nil || address.Name != "" || address.Address != raw {
		return "", false
	}

	at := strings.LastIndex(address.Address, "@")
	if at <= 0 {
		return "", false
	}
	domain := address.Address[at+1:]
	dot := strings.LastIndex(domain, ".")
	if dot <= 0 || dot == len(domain)-1 {
		return "", false
	}
	return address.Address, true
}

// IsPlaceholderEmail reports whether an address is a known throwaway or
// example value that must not become a company's canonical contact email. The
// address is still kept in the record's attribute list.
func IsPlaceholderEmail(email string) bool {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	local, domain := email[:at], email[at+1:]
	switch local {
	case "no-reply", "noreply", "donotreply", "do-not-reply":
		return true
	}
	switch domain {
	case "example.com", "example.org", "domain.com":
		return true
	}
	return false
}
