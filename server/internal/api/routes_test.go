package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"hubel/server/internal/business"
	"hubel/server/internal/ingest/sources/etrade"
	"hubel/server/pkg/truauth"
)

// stubAuth maps an API key to a fixed identity so the route-level auth test
// never calls TruAuth.
type stubAuth struct {
	identities map[string]*truauth.UserIdentity
}

func (s stubAuth) ValidateAPIKey(_ context.Context, apiKey string) (*truauth.UserIdentity, error) {
	if identity, ok := s.identities[apiKey]; ok {
		return identity, nil
	}
	return nil, truauth.ErrInvalidAPIKey
}

func (s stubAuth) GetSession(context.Context, string) (*truauth.SessionIdentity, error) {
	return nil, truauth.ErrInvalidSession
}

func (s stubAuth) RefreshCache() error { return nil }

// stubRegistryReader satisfies etrade.Reader for route wiring only.
type stubRegistryReader struct{}

func (stubRegistryReader) GetDetail(context.Context, string) (*business.Detail, error) {
	return nil, business.ErrNotFound
}
func (stubRegistryReader) GetProbe(context.Context, string) (*etrade.Probe, error) {
	return nil, etrade.ErrNotFound
}
func (stubRegistryReader) EnqueueFetch(context.Context, string) (bool, error) {
	return true, nil
}
func (stubRegistryReader) WorkerHealthy(context.Context, time.Duration) (bool, error) {
	return true, nil
}
func (stubRegistryReader) SourceRecords(context.Context, string) ([]etrade.SourceRecord, error) {
	return []etrade.SourceRecord{}, nil
}
func (stubRegistryReader) Status(context.Context) (*etrade.Status, error) {
	return &etrade.Status{Totals: map[etrade.ProbeStatus]int64{}}, nil
}

func adminApp(t *testing.T) *fiber.App {
	t.Helper()

	app := fiber.New()
	SetupRoutes(
		app,
		nil,
		nil,
		stubAuth{identities: map[string]*truauth.UserIdentity{
			"admin-key":  {UserID: "u-admin", Roles: []string{"admin"}},
			"owner-key":  {UserID: "u-owner", Roles: []string{"owner"}},
			"member-key": {UserID: "u-member", Roles: []string{"member"}},
			"user-key":   {UserID: "u-user", Roles: []string{"user"}},
		}},
		func(c *fiber.Ctx) error { return c.SendStatus(http.StatusOK) },
		nil,
		nil,
		0,
		0,
		stubRegistryReader{},
		nil,
	)
	return app
}

func doAdminRequest(t *testing.T, app *fiber.App, path, apiKey string) *http.Response {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := app.Test(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestAdminRegistryRoutesRequireAuth(t *testing.T) {
	app := adminApp(t)

	for _, path := range []string{
		"/api/v1/admin/registry/status",
		"/api/v1/admin/registry/tin/0036747459/source",
	} {
		assert.Equal(t, http.StatusUnauthorized, doAdminRequest(t, app, path, "").StatusCode, path)
		assert.Equal(t, http.StatusForbidden, doAdminRequest(t, app, path, "user-key").StatusCode, path)
	}
}

func TestAdminRegistryRoutesServeOwners(t *testing.T) {
	app := adminApp(t)

	status := doAdminRequest(t, app, "/api/v1/admin/registry/status", "owner-key")
	assert.Equal(t, http.StatusOK, status.StatusCode)
}

func TestAdminRegistryRoutesRejectMembers(t *testing.T) {
	app := adminApp(t)

	for _, path := range []string{
		"/api/v1/admin/registry/status",
		"/api/v1/admin/registry/tin/0036747459/source",
	} {
		assert.Equal(t, http.StatusForbidden, doAdminRequest(t, app, path, "member-key").StatusCode, path)
	}
}

func TestAdminRegistryRoutesServeAdmins(t *testing.T) {
	app := adminApp(t)

	status := doAdminRequest(t, app, "/api/v1/admin/registry/status", "admin-key")
	assert.Equal(t, http.StatusOK, status.StatusCode)

	source := doAdminRequest(t, app, "/api/v1/admin/registry/tin/0036747459/source", "admin-key")
	assert.Equal(t, http.StatusOK, source.StatusCode)

	bad := doAdminRequest(t, app, "/api/v1/admin/registry/tin/abc/source", "admin-key")
	assert.Equal(t, http.StatusBadRequest, bad.StatusCode)
}

func TestClaimsMeRouteRequiresAuth(t *testing.T) {
	app := adminApp(t)

	resp := doAdminRequest(t, app, "/api/v1/claims/me", "")
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
