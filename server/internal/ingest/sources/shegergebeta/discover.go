package shegergebeta

import (
	"encoding/json"
	"fmt"
	"strconv"

	"hubel/server/internal/ingest"
)

// indexQuery lists the published ids of one place type. The site itself pages
// its listing client-side; the stable id order makes the crawl resumable.
const indexQuery = `query Places($type: PlaceTypesEnum!, $limit: Int!, $offset: Int!) {
  places(
    where: {type: {_eq: $type}, status: {_in: [ACTIVE, PUBLISHED]}}
    orderBy: {id: ASC}
    limit: $limit
    offset: $offset
  ) {
    id
    type
  }
}`

type graphQLError struct {
	Message string `json:"message"`
}

type indexResponse struct {
	Data struct {
		Places []indexPlace `json:"places"`
	} `json:"data"`
	Errors []graphQLError `json:"errors"`
}

type indexPlace struct {
	ID   int64  `json:"id"`
	Type string `json:"type"`
}

// parseIndex turns one page of place ids into detail work and, while a full
// page comes back, the next index page.
func (a *Adapter) parseIndex(item ingest.WorkItem, body []byte) (ingest.Result, error) {
	typ, offset, ok := parseIndexKey(item.Key)
	if !ok {
		return ingest.Result{}, fmt.Errorf("shegergebeta: invalid index key %q: %w", item.Key, ingest.ErrPermanent)
	}
	spec, ok := placeTypeFor(typ)
	if !ok {
		return ingest.Result{}, fmt.Errorf("shegergebeta: unknown place type %q: %w", typ, ingest.ErrPermanent)
	}

	var response indexResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return ingest.Result{}, fmt.Errorf("shegergebeta: decode index %q: %w: %w", item.URL, err, ingest.ErrPermanent)
	}
	if err := graphQLFailure(response.Errors); err != nil {
		return ingest.Result{}, fmt.Errorf("shegergebeta: index %q: %w", item.Key, err)
	}

	next := make([]ingest.WorkItem, 0, len(response.Data.Places)+1)
	seen := make(map[int64]bool, len(response.Data.Places))
	for _, place := range response.Data.Places {
		if place.ID <= 0 || seen[place.ID] {
			continue
		}
		seen[place.ID] = true
		next = append(next, ingest.WorkItem{
			Kind:  KindDetail,
			URL:   a.detailURL(spec, place.ID),
			Key:   strconv.FormatInt(place.ID, 10),
			Depth: item.Depth + 1,
		})
	}
	if len(response.Data.Places) >= discoveryPageSize {
		next = append(next, ingest.WorkItem{
			Kind:  KindIndex,
			URL:   a.apiURL,
			Key:   indexKey(typ, offset+discoveryPageSize),
			Depth: item.Depth,
		})
	}
	return ingest.Result{Next: next}, nil
}

// graphQLFailure converts a GraphQL error list into a source error. Hasura
// returns HTTP 200 for query errors, so this is the only place they surface.
func graphQLFailure(errs []graphQLError) error {
	if len(errs) == 0 {
		return nil
	}
	message := errs[0].Message
	if message == "" {
		message = "graphql request failed"
	}
	return fmt.Errorf("%s: %w", message, ingest.ErrPermanent)
}
