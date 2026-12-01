package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	"hubel/server/internal/admin"
	"hubel/server/internal/api/middleware"
	"hubel/server/internal/database"
	ingeststore "hubel/server/internal/ingest/store"
	"hubel/server/pkg/truauth"
)

var adminTestPool *pgxpool.Pool

func TestMain(m *testing.M) {
	flag.Parse()
	if testing.Short() {
		os.Exit(m.Run())
	}
	ctx := context.Background()
	container, err := postgres.Run(ctx,
		"postgres:16-alpine",
		postgres.WithDatabase("hubel_admin_handlers_test"),
		postgres.WithUsername("test"),
		postgres.WithPassword("test"),
		testcontainers.WithWaitStrategy(
			wait.ForLog("database system is ready to accept connections").
				WithOccurrence(2).
				WithStartupTimeout(200*time.Second),
		),
	)
	if err != nil {
		panic(err)
	}
	connStr, err := container.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		panic(err)
	}
	pool, err := database.NewDatabase(connStr, database.Config{
		MaxOpenConns: 5, MaxIdleConns: 2, ConnMaxLifetime: 5 * time.Minute,
	})
	if err != nil {
		panic(err)
	}
	adminTestPool = pool
	if err := database.RunMigrations(pool); err != nil {
		panic(err)
	}
	code := m.Run()
	pool.Close()
	_ = container.Terminate(ctx)
	os.Exit(code)
}

type adminStubAuth struct{}

func (adminStubAuth) ValidateAPIKey(_ context.Context, apiKey string) (*truauth.UserIdentity, error) {
	switch apiKey {
	case "admin-key":
		return &truauth.UserIdentity{UserID: "u-admin", Email: "admin@example.test", Roles: []string{"admin"}}, nil
	case "user-key":
		return &truauth.UserIdentity{UserID: "u-user", Roles: []string{"user"}}, nil
	default:
		return nil, truauth.ErrInvalidAPIKey
	}
}

func (adminStubAuth) GetSession(context.Context, string) (*truauth.SessionIdentity, error) {
	return nil, truauth.ErrInvalidSession
}

func (adminStubAuth) RefreshCache() error { return nil }

func adminHandlerApp(t *testing.T) *fiber.App {
	t.Helper()
	if testing.Short() {
		t.Skip("skipping database test in short mode")
	}
	ctx := context.Background()
	_, err := adminTestPool.Exec(ctx, `
		TRUNCATE businesses, crawl_commands, crawl_worker_state, etrade_crawl_ranges
		RESTART IDENTITY CASCADE`)
	require.NoError(t, err)
	_, err = adminTestPool.Exec(ctx, `
		UPDATE crawl_control SET desired_state='stopped', version=1, note='', updated_by='system'`)
	require.NoError(t, err)
	_, err = adminTestPool.Exec(ctx, `
		UPDATE source_registry SET supports_retry=true, supports_reindex=true`)
	require.NoError(t, err)

	store := admin.NewStore(adminTestPool)
	handler := NewAdminHandler(store, ingeststore.New(adminTestPool), nil, time.Second, 1_000_000)

	app := fiber.New()
	group := app.Group("/api/v1/admin")
	group.Use(middleware.AuthMiddleware(adminStubAuth{}))
	group.Use(middleware.RequireRole("admin"))
	handler.Register(group)
	return app
}

func adminRequest(t *testing.T, app *fiber.App, method, path, key string, body any) *http.Response {
	t.Helper()
	var reader *bytes.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(data)
	} else {
		reader = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := app.Test(req)
	require.NoError(t, err)
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func TestAdminRoutesRequireAdmin(t *testing.T) {
	app := adminHandlerApp(t)
	for _, path := range []string{
		"/api/v1/admin/me", "/api/v1/admin/overview", "/api/v1/admin/sources",
		"/api/v1/admin/commands", "/api/v1/admin/companies", "/api/v1/admin/claims",
	} {
		assert.Equal(t, http.StatusUnauthorized, adminRequest(t, app, "GET", path, "", nil).StatusCode, path)
		assert.Equal(t, http.StatusForbidden, adminRequest(t, app, "GET", path, "user-key", nil).StatusCode, path)
	}
}

func TestAdminMeAndOverview(t *testing.T) {
	app := adminHandlerApp(t)
	ctx := context.Background()
	_, err := adminTestPool.Exec(ctx, `
		INSERT INTO businesses (tin, registered_name, normalized_name, business_type, operational_status, data_source)
		VALUES ('5000000001', 'Test Co', 'test co', 'sole_proprietorship', 'active', 'manual')`)
	require.NoError(t, err)

	resp := adminRequest(t, app, "GET", "/api/v1/admin/me", "admin-key", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var me struct {
		Data struct {
			UserID string   `json:"user_id"`
			Email  string   `json:"email"`
			Roles  []string `json:"roles"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&me))
	assert.Equal(t, "u-admin", me.Data.UserID)
	assert.Equal(t, "admin@example.test", me.Data.Email)

	resp = adminRequest(t, app, "GET", "/api/v1/admin/overview", "admin-key", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var overview struct {
		Data struct {
			Businesses struct {
				Total     int64 `json:"total"`
				Unclaimed int64 `json:"unclaimed"`
			} `json:"businesses"`
			Sources []struct {
				Source string `json:"source"`
			} `json:"sources"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&overview))
	assert.Equal(t, int64(1), overview.Data.Businesses.Total)
	assert.Equal(t, int64(1), overview.Data.Businesses.Unclaimed)
	require.Len(t, overview.Data.Sources, 7)
	assert.ElementsMatch(t, []string{"etrade", "addisbiz", "reporterjobs", "ethiojobs", "ethyp", "hulunem", "shegergebeta"},
		[]string{
			overview.Data.Sources[0].Source,
			overview.Data.Sources[1].Source,
			overview.Data.Sources[2].Source,
			overview.Data.Sources[3].Source,
			overview.Data.Sources[4].Source,
			overview.Data.Sources[5].Source,
			overview.Data.Sources[6].Source,
		})
}

func TestAdminPaginationClamps(t *testing.T) {
	app := adminHandlerApp(t)

	resp := adminRequest(t, app, "GET", "/api/v1/admin/companies?per_page=500&page=0", "admin-key", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var page struct {
		Meta struct {
			Page    int `json:"page"`
			PerPage int `json:"per_page"`
		} `json:"meta"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&page))
	assert.Equal(t, 1, page.Meta.Page)
	assert.Equal(t, 100, page.Meta.PerPage)
}

func TestAdminCommandValidation(t *testing.T) {
	app := adminHandlerApp(t)

	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/owner/commands", "admin-key",
		map[string]any{"command": "start"})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp = adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/commands", "admin-key",
		map[string]any{"command": "bogus"})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	_, err := adminTestPool.Exec(context.Background(),
		`UPDATE source_registry SET supports_retry = false WHERE source = 'etrade'`)
	require.NoError(t, err)
	resp = adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/commands", "admin-key",
		map[string]any{"command": "retry"})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp = adminRequest(t, app, "GET", "/api/v1/admin/sources/missing/status", "admin-key", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	_, err = adminTestPool.Exec(context.Background(), `
		INSERT INTO crawl_worker_state (source, worker_id, mode, env_enabled, daily_budget, last_seen)
		VALUES ('addisbiz', 'w1', 'disabled', false, 100000, now())`)
	require.NoError(t, err)
	resp = adminRequest(t, app, "POST", "/api/v1/admin/sources/addisbiz/commands", "admin-key",
		map[string]any{"command": "start"})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
}

func TestAdminCreateCommandAccepted(t *testing.T) {
	app := adminHandlerApp(t)

	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/addisbiz/commands", "admin-key",
		map[string]any{"command": "start", "reason": "go"})
	require.Equal(t, http.StatusAccepted, resp.StatusCode)
	var body struct {
		Data struct {
			Command struct {
				Command string `json:"command"`
			} `json:"command"`
			Control struct {
				DesiredState string `json:"desired_state"`
			} `json:"control"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "start", body.Data.Command.Command)
	assert.Equal(t, "running", body.Data.Control.DesiredState)
}

func TestAdminCreateRange(t *testing.T) {
	app := adminHandlerApp(t)
	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	require.Equal(t, 201, resp.StatusCode)

	var body struct {
		Data admin.CrawlerRange `json:"data"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&body))
	assert.Equal(t, "manual-0067000000-0067999999", body.Data.Name)
	assert.Equal(t, int64(67_000_000), body.Data.StartTIN)
	assert.Equal(t, "queued", body.Data.Status)
}

func TestAdminCreateRangeRejectsDuplicateAndBadPrefix(t *testing.T) {
	app := adminHandlerApp(t)
	first := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	require.Equal(t, 201, first.StatusCode)

	duplicate := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	assert.Equal(t, 409, duplicate.StatusCode)

	bad := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "067"})
	assert.Equal(t, 400, bad.StatusCode)
}

func TestAdminUpdateAndDeleteRange(t *testing.T) {
	app := adminHandlerApp(t)
	created := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/ranges", "admin-key",
		map[string]any{"prefix": "0068"})
	require.Equal(t, 201, created.StatusCode)

	var body struct {
		Data admin.CrawlerRange `json:"data"`
	}
	require.NoError(t, json.NewDecoder(created.Body).Decode(&body))

	patched := adminRequest(t, app, "PATCH",
		"/api/v1/admin/sources/etrade/ranges/"+body.Data.ID.String(), "admin-key",
		map[string]any{"status": "paused"})
	require.Equal(t, 200, patched.StatusCode)
	var updated struct {
		Data admin.CrawlerRange `json:"data"`
	}
	require.NoError(t, json.NewDecoder(patched.Body).Decode(&updated))
	assert.Equal(t, "paused", updated.Data.Status)

	deleted := adminRequest(t, app, "DELETE",
		"/api/v1/admin/sources/etrade/ranges/"+body.Data.ID.String(), "admin-key", nil)
	assert.Equal(t, 204, deleted.StatusCode)

	missing := adminRequest(t, app, "PATCH",
		"/api/v1/admin/sources/etrade/ranges/"+body.Data.ID.String(), "admin-key",
		map[string]any{"status": "paused"})
	assert.Equal(t, 404, missing.StatusCode)
}

func TestAdminRangeRoutesAreEtradeOnly(t *testing.T) {
	app := adminHandlerApp(t)
	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/addisbiz/ranges", "admin-key",
		map[string]any{"prefix": "0067"})
	assert.Equal(t, 400, resp.StatusCode)
}

func TestAdminSurveyRejectsWhileRunning(t *testing.T) {
	app := adminHandlerApp(t)
	_, err := adminTestPool.Exec(context.Background(),
		`UPDATE crawl_control SET desired_state='running' WHERE source='etrade'`)
	require.NoError(t, err)

	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/survey", "admin-key",
		map[string]any{"anchors": []int64{67_000_000}})
	assert.Equal(t, 409, resp.StatusCode)
}

func TestAdminSurveyRecordsCommand(t *testing.T) {
	app := adminHandlerApp(t)
	resp := adminRequest(t, app, "POST", "/api/v1/admin/sources/etrade/survey", "admin-key",
		map[string]any{"anchors": []int64{67_000_000}, "samples": 50, "seed": true})
	require.Equal(t, 202, resp.StatusCode)

	var command string
	require.NoError(t, adminTestPool.QueryRow(context.Background(),
		`SELECT command FROM crawl_commands WHERE source='etrade' ORDER BY id DESC LIMIT 1`).Scan(&command))
	assert.Equal(t, "survey", command)
}
