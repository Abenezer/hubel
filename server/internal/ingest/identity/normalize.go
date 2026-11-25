// Package identity normalizes the identity-bearing fields of an ingested
// record and scores candidate matches. It is pure: it never touches the
// database, the network, or the clock, so the publisher can call it inside a
// transaction and the rules can be tested in isolation.
//
// Normalization here is for matching only. Callers must keep the published
// string for display; NormalizeName intentionally discards casing.
package identity

import (
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// ethiopianCountryCode is the canonical prefix NormalizePhone emits.
const ethiopianCountryCode = "+251"

// legalSuffixPhrases are removed from the front and back of a normalized name.
// They are matched as token sequences after punctuation has become whitespace,
// so "P.L.C.", "P L C", and "PLC" all collapse to the same tokens. The list is
// exactly the one in design §10.5; do not add suffixes here without updating
// the design.
var legalSuffixPhrases = [][]string{
	{"private", "limited", "company"},
	{"share", "company"},
	{"p", "l", "c"},
	{"s", "c"},
	{"plc"},
	{"ኃ", "የተ", "የግ", "ማ"},
}

// NormalizeName returns the matching key for a business name: Unicode NFKC,
// full case folding, punctuation and symbols replaced by spaces, legal
// suffixes removed, and whitespace collapsed.
//
// Generic tokens such as "hotel", "trading", and "enterprise" are deliberately
// retained. Removing them would erase short names ("Addis Hotel" would become
// "addis") and corrupt blocking keys; design §10.5 wants them down-weighted at
// the matching stage, which receives the normalized string and applies its own
// weighting. A name that consists only of suffixes normalizes to "".
func NormalizeName(s string) string {
	folded := cases.Fold().String(norm.NFKC.String(s))

	tokens := make([]string, 0, 8)
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			tokens = append(tokens, b.String())
			b.Reset()
		}
	}
	for _, r := range folded {
		// Letters, digits, and combining marks survive; punctuation, symbols,
		// and whitespace become token boundaries.
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) {
			b.WriteRune(r)
			continue
		}
		flush()
	}
	flush()

	tokens = trimLegalSuffixes(tokens)
	return strings.Join(tokens, " ")
}

// trimLegalSuffixes removes matching suffix phrases from either end until the
// token list stops changing, so "Abay PLC Share Company" becomes "abay".
func trimLegalSuffixes(tokens []string) []string {
	for {
		changed := false
		for _, phrase := range legalSuffixPhrases {
			if len(tokens) >= len(phrase) && hasPrefixTokens(tokens, phrase) {
				tokens = tokens[len(phrase):]
				changed = true
			}
			if len(tokens) >= len(phrase) && hasSuffixTokens(tokens, phrase) {
				tokens = tokens[:len(tokens)-len(phrase)]
				changed = true
			}
		}
		if !changed || len(tokens) == 0 {
			return tokens
		}
	}
}

func hasPrefixTokens(tokens, phrase []string) bool {
	for i, p := range phrase {
		if tokens[i] != p {
			return false
		}
	}
	return true
}

func hasSuffixTokens(tokens, phrase []string) bool {
	offset := len(tokens) - len(phrase)
	for i, p := range phrase {
		if tokens[offset+i] != p {
			return false
		}
	}
	return true
}

// NormalizePhone returns an E.164 number when the input is a derivable
// Ethiopian number and the last nine digits for blocking. Inputs that are not
// Ethiopian numbers are returned cleaned of separators (in the first return
// value) so callers still have a stable key; the last-nine value is the final
// nine digits.
//
// Truncated listings ("+25111433...") are never promoted: both results are
// empty, because a partial number must not block or score as an exact phone.
func NormalizePhone(s string) (e164, last9 string) {
	if strings.Contains(s, "...") || strings.Contains(s, "…") {
		return "", ""
	}
	digits := digitsOnly(s)
	if digits == "" {
		return "", ""
	}

	national := digits
	switch {
	case strings.HasPrefix(digits, "00251"):
		national = digits[len("00251"):]
	case strings.HasPrefix(digits, "251"):
		national = digits[len("251"):]
	case strings.HasPrefix(digits, "0"):
		national = digits[1:]
	}
	// A country code followed by a trunk zero ("+251 091 ...").
	if len(national) == 10 && national[0] == '0' {
		national = national[1:]
	}

	if isEthiopianNational(national) {
		return ethiopianCountryCode + national, national
	}
	return cleanedNumber(s, digits), lastDigits(digits, 9)
}

// isEthiopianNational reports whether s looks like a nine-digit Ethiopian
// subscriber number: mobile prefixes (9, 7) and landline area codes (1–5) all
// start in 1–9.
func isEthiopianNational(s string) bool {
	if len(s) != 9 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s[0] >= '1' && s[0] <= '9'
}

// cleanedNumber keeps the international "+" the publisher wrote, if any, while
// dropping separators.
func cleanedNumber(raw, digits string) string {
	if strings.HasPrefix(strings.TrimSpace(raw), "+") {
		return "+" + digits
	}
	return digits
}

func digitsOnly(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func lastDigits(digits string, n int) string {
	if len(digits) <= n {
		return digits
	}
	return digits[len(digits)-n:]
}

// NormalizeDomain returns the blocking key for a website: lowercase host with
// the scheme, "www." prefix, path, port, and query removed. Strings that do not
// yield a plausible hostname ("not a url", "localhost") return "".
func NormalizeDomain(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "//" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	host = strings.TrimSuffix(host, ".")
	host = strings.TrimPrefix(host, "www.")
	if !isPlausibleHost(host) {
		return ""
	}
	return host
}

// isPlausibleHost requires at least one dot and legal label characters. This
// rejects free text while accepting IDN labels.
func isPlausibleHost(host string) bool {
	if host == "" || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' {
				continue
			}
			return false
		}
	}
	return true
}
