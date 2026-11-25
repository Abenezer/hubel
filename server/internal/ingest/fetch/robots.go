package fetch

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"hubel/server/internal/ingest"
)

// robotsFile is a parsed robots.txt. Groups are kept in file order; rules are
// resolved for the client's product token at match time.
type robotsFile struct {
	groups []robotsGroup
}

type robotsGroup struct {
	agents []string
	rules  []robotsRule
}

type robotsRule struct {
	allow bool
	path  string
}

// parseRobots reads the RFC 9309 group syntax. Unknown fields (Sitemap,
// Content-Signal, Crawl-delay) are ignored. A rule before any user-agent line
// is discarded, and an empty Disallow/Allow value places no restriction.
func parseRobots(r io.Reader) (*robotsFile, error) {
	file := &robotsFile{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxRobotsBytes)

	var current *robotsGroup
	flush := func() {
		if current != nil && len(current.agents) > 0 {
			file.groups = append(file.groups, *current)
		}
		current = nil
	}

	for scanner.Scan() {
		line := scanner.Text()
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			// RFC 9309 allows empty lines and comments between a group's
			// user-agent lines and its rules, and between rules. A group ends
			// only when the next user-agent line arrives or at EOF.
			continue
		}

		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)

		switch key {
		case "user-agent":
			if current != nil && len(current.rules) > 0 {
				flush()
			}
			if current == nil {
				current = &robotsGroup{}
			}
			current.agents = append(current.agents, productToken(value))
		case "allow", "disallow":
			if current == nil || value == "" {
				continue
			}
			current.rules = append(current.rules, robotsRule{allow: key == "allow", path: value})
		}
	}
	flush()

	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return file, nil
}

// rulesFor returns the rules that apply to token. An exact product-token group
// wins outright over the wildcard group; only when no exact group exists do the
// wildcard rules apply.
func (f *robotsFile) rulesFor(token string) []robotsRule {
	var exact, wildcard []robotsRule
	exactFound, wildcardFound := false, false

	for _, group := range f.groups {
		isExact, isWildcard := false, false
		for _, agent := range group.agents {
			switch {
			case agent == "*":
				isWildcard = true
			case agent == token:
				isExact = true
			}
		}
		if isExact {
			exactFound = true
			exact = append(exact, group.rules...)
		}
		if isWildcard {
			wildcardFound = true
			wildcard = append(wildcard, group.rules...)
		}
	}

	if exactFound {
		return exact
	}
	if wildcardFound {
		return wildcard
	}
	return nil
}

func (f *robotsFile) allowed(path, token string) bool {
	return rulesAllow(f.rulesFor(token), path)
}

// rulesAllow applies the longest matching rule; on a tie Allow wins (RFC 9309).
func rulesAllow(rules []robotsRule, path string) bool {
	allowed := true
	best := -1
	for _, rule := range rules {
		if !matchRobotsPath(rule.path, path) {
			continue
		}
		specificity := robotsSpecificity(rule.path)
		if specificity > best || (specificity == best && rule.allow && !allowed) {
			best = specificity
			allowed = rule.allow
		}
	}
	return allowed
}

// productToken extracts the lower-case product token from a user agent:
// "HubelBot/1.0 (+https://example/bot)" becomes "hubelbot".
func productToken(userAgent string) string {
	ua := strings.TrimSpace(userAgent)
	if ua == "" {
		return "hubelbot"
	}
	if idx := strings.IndexAny(ua, " \t"); idx >= 0 {
		ua = ua[:idx]
	}
	if idx := strings.IndexByte(ua, '/'); idx >= 0 {
		ua = ua[:idx]
	}
	ua = strings.ToLower(strings.TrimSpace(ua))
	if ua == "" {
		return "hubelbot"
	}
	return ua
}

func robotsSpecificity(pattern string) int {
	return len(strings.TrimSuffix(pattern, "$"))
}

// matchRobotsPath supports the de-facto prefix rules plus * and $ wildcards.
func matchRobotsPath(pattern, path string) bool {
	if pattern == "" {
		return false
	}

	anchored := strings.HasSuffix(pattern, "$")
	if anchored {
		pattern = strings.TrimSuffix(pattern, "$")
	}
	if pattern == "" {
		return anchored && path == ""
	}
	if !strings.Contains(pattern, "*") {
		if anchored {
			return path == pattern
		}
		return strings.HasPrefix(path, pattern)
	}

	parts := strings.Split(pattern, "*")
	if !strings.HasPrefix(path, parts[0]) {
		return false
	}

	pos := len(parts[0])
	middle := parts[1:]
	last := middle[len(middle)-1]
	for _, part := range middle[:len(middle)-1] {
		idx := strings.Index(path[pos:], part)
		if idx < 0 {
			return false
		}
		pos += idx + len(part)
	}
	if anchored {
		return strings.HasSuffix(path, last) && len(path)-len(last) >= pos
	}
	return strings.Contains(path[pos:], last)
}

// checkRobots enforces the cached policy for the target's host.
func (c *Client) checkRobots(ctx context.Context, target *url.URL) error {
	key := strings.ToLower(target.Scheme + "://" + target.Host)

	c.stateMu.Lock()
	rules, cached := c.robots[key]
	c.stateMu.Unlock()

	if !cached {
		loaded, err := c.loadRobots(ctx, target)
		if err != nil {
			return err
		}
		rules = loaded
		c.stateMu.Lock()
		c.robots[key] = rules
		c.stateMu.Unlock()
	}

	path := target.Path
	if path == "" {
		path = "/"
	}
	if !rulesAllow(rules, path) {
		return fmt.Errorf("fetch %s: robots.txt disallows %s for %s: %w",
			target, path, productToken(c.cfg.UserAgent), ingest.ErrRobotsDisallowed)
	}
	return nil
}

// loadRobots fetches and parses robots.txt once. It deliberately does not
// retry: a 5xx is reported as transient for the caller to handle, while a
// missing or otherwise unavailable robots.txt permits all paths.
func (c *Client) loadRobots(ctx context.Context, target *url.URL) ([]robotsRule, error) {
	robotsURL := &url.URL{Scheme: target.Scheme, Host: target.Host, Path: "/robots.txt"}

	if err := c.pace(ctx); err != nil {
		return nil, err
	}

	robotsCtx := ctx
	if c.cfg.Timeout > 0 {
		var cancel context.CancelFunc
		robotsCtx, cancel = context.WithTimeout(ctx, c.cfg.Timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(robotsCtx, http.MethodGet, robotsURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("robots %s: %v: %w", robotsURL, err, ingest.ErrTransient)
	}
	c.applyHeaders(req)
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	req.Header.Set("Accept-Encoding", "gzip")

	httpClient := *c.httpClient
	httpClient.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("robots: too many redirects: %w", ingest.ErrTransient)
		}
		if !sameHost(next.URL.Host, target.Host) {
			return fmt.Errorf("robots: off-site redirect: %w", ingest.ErrTransient)
		}
		return nil
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("robots %s: %v: %w", robotsURL, err, ingest.ErrTransient)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("robots %s: http %d: %w", robotsURL, resp.StatusCode, ingest.ErrTransient)
	case resp.StatusCode == http.StatusUnauthorized,
		resp.StatusCode == http.StatusForbidden,
		resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("robots %s: http %d: %w", robotsURL, resp.StatusCode, ingest.ErrRateLimited)
	case resp.StatusCode >= 300 && resp.StatusCode <= 399:
		return nil, fmt.Errorf("robots %s: http %d: %w", robotsURL, resp.StatusCode, ingest.ErrTransient)
	case resp.StatusCode >= 200 && resp.StatusCode <= 299:
		body, err := readBody(resp, maxRobotsBytes)
		if err != nil {
			return nil, fmt.Errorf("robots %s: %v: %w", robotsURL, err, ingest.ErrTransient)
		}
		file, err := parseRobots(bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("robots %s: %v: %w", robotsURL, err, ingest.ErrTransient)
		}
		return file.rulesFor(productToken(c.cfg.UserAgent)), nil
	default:
		// 4xx (including 404 and 410): robots.txt is unavailable, so every
		// path is permitted.
		return nil, nil
	}
}
