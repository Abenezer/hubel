// Package shegergebeta is the PageSource adapter for the Sheger Gebeta place
// directory (shegergebeta.com). The public site renders its listing client-side
// from a GraphQL API, so the adapter asks the shared page driver for JSON POSTs
// instead of HTML GETs: the discovery work item reads the place ids for each
// published type and the detail work item reads one place with all of its
// locations, amenities, hours, contacts, and media. The driver still owns
// pacing, robots policy, retries, the daily budget, persistence, and publishing.
package shegergebeta

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"hubel/server/internal/ingest"
)

const (
	// BaseURL is the canonical public origin used for record links.
	BaseURL = "https://shegergebeta.com"
	// APIURL is the anonymous GraphQL endpoint the public site itself uses.
	APIURL = "https://graph.shegergebeta.com/v1/graphql"

	// KindIndex is one page of place ids for a published type.
	KindIndex = "index"
	// KindDetail is one place and its related rows.
	KindDetail = "detail"

	recordKind = "listing"

	// discoveryPageSize is the number of ids requested per index page.
	discoveryPageSize = 100
)

// Adapter implements ingest.PageSource and ingest.RequestSource.
type Adapter struct {
	baseURL string
	apiURL  string
}

var _ ingest.PageSource = (*Adapter)(nil)
var _ ingest.RequestSource = (*Adapter)(nil)
var _ ingest.ContentTypeAcceptor = (*Adapter)(nil)

// New returns an adapter configured for the live site.
func New() *Adapter { return &Adapter{baseURL: BaseURL, apiURL: APIURL} }

// NewWithBases lets tests point the adapter at local servers. Production always
// uses New.
func NewWithBases(baseURL, apiURL string) *Adapter {
	return &Adapter{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiURL:  strings.TrimRight(apiURL, "/"),
	}
}

// Name is the source registry name.
func (a *Adapter) Name() string { return "shegergebeta" }

// Seeds returns one discovery page per published place type. Each discovery
// page discovers its own detail work and its own pagination.
func (a *Adapter) Seeds() []ingest.WorkItem {
	seeds := make([]ingest.WorkItem, 0, len(placeTypes))
	for _, spec := range placeTypes {
		seeds = append(seeds, ingest.WorkItem{
			Kind:  KindIndex,
			URL:   a.apiURL,
			Key:   indexKey(spec.Type, 0),
			Depth: 0,
		})
	}
	return seeds
}

// Accepts declares the content types each work kind may return. Both kinds are
// GraphQL JSON responses.
func (a *Adapter) Accepts(kind, contentType string) bool {
	switch kind {
	case KindIndex, KindDetail:
		return containsMediaType(contentType, "application/json")
	default:
		return false
	}
}

// Request builds the GraphQL POST for one work item.
func (a *Adapter) Request(item ingest.WorkItem) (ingest.Request, error) {
	body, err := a.requestBody(item)
	if err != nil {
		return ingest.Request{}, err
	}
	return ingest.Request{
		Method:      http.MethodPost,
		URL:         a.apiURL,
		ContentType: "application/json",
		Body:        body,
	}, nil
}

func (a *Adapter) requestBody(item ingest.WorkItem) ([]byte, error) {
	switch item.Kind {
	case KindIndex:
		typ, offset, ok := parseIndexKey(item.Key)
		if !ok {
			return nil, fmt.Errorf("shegergebeta: invalid index key %q: %w", item.Key, ingest.ErrPermanent)
		}
		return marshalRequest(indexQuery, map[string]any{
			"type":   typ,
			"limit":  discoveryPageSize,
			"offset": offset,
		})
	case KindDetail:
		id, err := strconv.ParseInt(strings.TrimSpace(item.Key), 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("shegergebeta: invalid place key %q: %w", item.Key, ingest.ErrPermanent)
		}
		return marshalRequest(detailQuery, map[string]any{"id": id})
	default:
		return nil, fmt.Errorf("shegergebeta: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
	}
}

// Parse dispatches one fetched GraphQL response to its extractor.
func (a *Adapter) Parse(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	switch item.Kind {
	case KindIndex:
		return a.parseIndex(item, body)
	case KindDetail:
		return a.parseDetail(item, body)
	default:
		return ingest.Result{}, fmt.Errorf("shegergebeta: unknown work kind %q: %w", item.Kind, ingest.ErrPermanent)
	}
}

// detailURL returns the public profile page for one place.
func (a *Adapter) detailURL(spec placeType, id int64) string {
	return a.baseURL + "/" + spec.Path + "/" + strconv.FormatInt(id, 10)
}

// indexKey encodes the type and offset because the shared work row stores only
// the key and the URL.
func indexKey(typ string, offset int) string {
	return "list:" + typ + ":" + strconv.Itoa(offset)
}

func parseIndexKey(key string) (string, int, bool) {
	parts := strings.Split(strings.TrimSpace(key), ":")
	if len(parts) != 3 || parts[0] != "list" {
		return "", 0, false
	}
	if _, ok := placeTypeFor(parts[1]); !ok {
		return "", 0, false
	}
	offset, err := strconv.Atoi(parts[2])
	if err != nil || offset < 0 {
		return "", 0, false
	}
	return parts[1], offset, true
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func marshalRequest(query string, variables map[string]any) ([]byte, error) {
	body, err := json.Marshal(graphQLRequest{Query: query, Variables: variables})
	if err != nil {
		return nil, fmt.Errorf("shegergebeta: encode request: %w: %w", err, ingest.ErrPermanent)
	}
	return body, nil
}

func containsMediaType(contentType, want string) bool {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return false
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
		return strings.EqualFold(mediaType, want)
	}
	return strings.EqualFold(contentType, want)
}
