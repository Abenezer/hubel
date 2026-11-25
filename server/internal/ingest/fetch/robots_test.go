package fetch

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

func parseRobotsText(t *testing.T, text string) *robotsFile {
	t.Helper()
	file, err := parseRobots(strings.NewReader(text))
	require.NoError(t, err)
	return file
}

func TestRobotsMostSpecificGroupWins(t *testing.T) {
	file := parseRobotsText(t, `
User-agent: *
Disallow: /

User-agent: HubelBot
Disallow: /private
`)

	assert.True(t, file.allowed("/public", "hubelbot"), "exact group has no rule for /public")
	assert.False(t, file.allowed("/private/page", "hubelbot"), "exact group disallows /private")
	assert.False(t, file.allowed("/anything", "otherbot"), "star group disallows everything")
}

func TestRobotsLongestMatchWins(t *testing.T) {
	file := parseRobotsText(t, `
User-agent: *
Disallow: /a
Allow: /a/b
`)

	assert.True(t, file.allowed("/a/b/c", "hubelbot"), "longer Allow wins")
	assert.False(t, file.allowed("/a/x", "hubelbot"), "shorter Disallow still applies")
}

func TestRobotsAllowWinsTie(t *testing.T) {
	file := parseRobotsText(t, `
User-agent: *
Disallow: /same
Allow: /same
`)

	assert.True(t, file.allowed("/same", "hubelbot"), "equal-length Allow wins the tie")
}

func TestRobotsProductTokenMatching(t *testing.T) {
	assert.Equal(t, "hubelbot", productToken("HubelBot/1.0 (+https://hubel.example/bot)"))
	assert.Equal(t, "hubelbot", productToken("  hubelbot "))
	assert.Equal(t, "hubelbot", productToken(""))
}

func TestRobotsWildcardPaths(t *testing.T) {
	file := parseRobotsText(t, `
User-agent: *
Disallow: /search
Disallow: /*.pdf$
`)

	assert.False(t, file.allowed("/search/results", "hubelbot"))
	assert.False(t, file.allowed("/files/report.pdf", "hubelbot"))
	assert.True(t, file.allowed("/files/report.pdf.html", "hubelbot"), "$ anchors the match")
}

func TestRobotsDisallowBlocksPath(t *testing.T) {
	const policy = `
User-agent: ClaudeBot
Disallow: /

User-agent: HubelBot
Disallow: /private
Allow: /
`
	var pageCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, policy)
			return
		}
		pageCalls.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)

	resp, err := client.Get(context.Background(), srv.URL+"/business")
	require.NoError(t, err, "HubelBot is allowed where ClaudeBot is not")
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	_, err = client.Get(context.Background(), srv.URL+"/private/secret")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ingest.ErrRobotsDisallowed), "got %v", err)
	assert.Equal(t, int32(1), pageCalls.Load(), "disallowed path must not be fetched")
}

func TestRobotsMissingAllowsAll(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	resp, err := client.Get(context.Background(), srv.URL+"/anything")
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestRobotsServerErrorIsTransient(t *testing.T) {
	var robotsCalls, pageCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			robotsCalls.Add(1)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		pageCalls.Add(1)
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	_, err := client.Get(context.Background(), srv.URL+"/page")
	require.Error(t, err)
	assert.True(t, errors.Is(err, ingest.ErrTransient), "got %v", err)
	assert.Equal(t, int32(1), robotsCalls.Load(), "robots fetch is not retried")
	assert.Equal(t, int32(0), pageCalls.Load(), "page must not be fetched without robots policy")
}

func TestRobotsCommentsAndBlankLinesInsideGroup(t *testing.T) {
	file := parseRobotsText(t, `
User-agent: *
# section comment

Disallow: /admin

# another comment
Disallow: /private
`)

	assert.False(t, file.allowed("/admin", "hubelbot"), "rules after comments and blank lines must apply")
	assert.False(t, file.allowed("/private", "hubelbot"), "blank lines between rules must not end the group")
	assert.True(t, file.allowed("/public", "hubelbot"))
}

func TestRobotsMultipleUserAgentsSeparatedByComment(t *testing.T) {
	file := parseRobotsText(t, `
User-agent: AlphaBot
# shared policy
User-agent: HubelBot

Disallow: /shared
`)

	assert.False(t, file.allowed("/shared", "alphabot"), "both user-agent lines belong to one group")
	assert.False(t, file.allowed("/shared", "hubelbot"))
	assert.True(t, file.allowed("/shared", "otherbot"), "no wildcard group applies")
}

func TestRobotsFetchedOncePerHost(t *testing.T) {
	var robotsCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			robotsCalls.Add(1)
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>ok</html>")
	}))
	defer srv.Close()

	client, _ := newTestClient(t, srv, nil)
	_, err := client.Get(context.Background(), srv.URL+"/one")
	require.NoError(t, err)
	_, err = client.Get(context.Background(), srv.URL+"/two")
	require.NoError(t, err)

	assert.Equal(t, int32(1), robotsCalls.Load(), "robots.txt must be cached per host")
}
