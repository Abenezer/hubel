package pagecrawl

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/ingest"
)

type requestSource struct {
	req  ingest.Request
	err  error
	name string
}

func (s *requestSource) Name() string             { return s.name }
func (s *requestSource) Seeds() []ingest.WorkItem { return nil }
func (s *requestSource) Parse(ingest.WorkItem, []byte) (ingest.Result, error) {
	return ingest.Result{}, nil
}
func (s *requestSource) Request(ingest.WorkItem) (ingest.Request, error) {
	return s.req, s.err
}

type plainSource struct{}

func (plainSource) Name() string                                         { return "plain" }
func (plainSource) Seeds() []ingest.WorkItem                             { return nil }
func (plainSource) Parse(ingest.WorkItem, []byte) (ingest.Result, error) { return ingest.Result{}, nil }

type getFetcher struct {
	url string
}

func (f *getFetcher) Get(_ context.Context, url string) (ingest.Response, error) {
	f.url = url
	return ingest.Response{StatusCode: 200, Body: []byte("get")}, nil
}

type postFetcher struct {
	getFetcher
	url         string
	contentType string
	body        string
}

func (f *postFetcher) Post(_ context.Context, url, contentType string, body []byte) (ingest.Response, error) {
	f.url = url
	f.contentType = contentType
	f.body = string(body)
	return ingest.Response{StatusCode: 200, Body: []byte("post")}, nil
}

func TestFetchItemUsesGetForPlainSources(t *testing.T) {
	fetcher := &getFetcher{}
	resp, err := fetchItem(context.Background(), plainSource{}, fetcher, ingest.WorkItem{URL: "https://example.test/a"})
	require.NoError(t, err)
	assert.Equal(t, "get", string(resp.Body))
	assert.Equal(t, "https://example.test/a", fetcher.url)
}

func TestFetchItemDispatchesPostRequests(t *testing.T) {
	fetcher := &postFetcher{}
	src := &requestSource{req: ingest.Request{
		Method:      "POST",
		URL:         "https://api.test/graphql",
		ContentType: "application/json",
		Body:        []byte(`{"query":"{ ok }"}`),
	}}
	item := ingest.WorkItem{URL: "https://example.test/detail"}

	_, err := fetchItem(context.Background(), src, fetcher, item)
	require.NoError(t, err)
	assert.Equal(t, "https://api.test/graphql", fetcher.url)
	assert.Equal(t, "application/json", fetcher.contentType)
	assert.Equal(t, `{"query":"{ ok }"}`, fetcher.body)
}

func TestFetchItemFallsBackToItemURL(t *testing.T) {
	fetcher := &postFetcher{}
	src := &requestSource{req: ingest.Request{Method: "POST", Body: []byte("{}")}}
	item := ingest.WorkItem{URL: "https://example.test/detail"}

	_, err := fetchItem(context.Background(), src, fetcher, item)
	require.NoError(t, err)
	assert.Equal(t, item.URL, fetcher.url)
}

func TestFetchItemRejectsPostWithoutPoster(t *testing.T) {
	src := &requestSource{req: ingest.Request{Method: "POST"}}
	_, err := fetchItem(context.Background(), src, &getFetcher{}, ingest.WorkItem{URL: "https://example.test"})
	require.ErrorIs(t, err, ingest.ErrPermanent)
}

func TestFetchItemRejectsUnknownMethod(t *testing.T) {
	src := &requestSource{req: ingest.Request{Method: "DELETE"}}
	_, err := fetchItem(context.Background(), src, &postFetcher{}, ingest.WorkItem{URL: "https://example.test"})
	require.ErrorIs(t, err, ingest.ErrPermanent)
}

func TestRequestSourceErrorIsReturned(t *testing.T) {
	src := &requestSource{err: ingest.ErrPermanent}
	_, err := fetchItem(context.Background(), src, &getFetcher{}, ingest.WorkItem{URL: "https://example.test"})
	require.ErrorIs(t, err, ingest.ErrPermanent)
}
