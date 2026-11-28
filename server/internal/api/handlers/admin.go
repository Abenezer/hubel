package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"

	"hubel/server/internal/admin"
	"hubel/server/internal/api/middleware"
	"hubel/server/internal/ingest/sources/etrade"
	ingeststore "hubel/server/internal/ingest/store"
)

const (
	defaultAdminPageSize = 50
	maxAdminPageSize     = 100
	defaultAdminTimeout  = 5 * time.Second
)

// AdminHandler serves the internal admin API. It reads through admin.Store and
// never constructs an ingest.Source.
type AdminHandler struct {
	store         *admin.Store
	runStore      *ingeststore.Postgres
	etradeReader  etrade.Reader
	timeout       time.Duration
	maxRangeWidth int64
}

// NewAdminHandler creates the admin HTTP handler.
func NewAdminHandler(
	store *admin.Store,
	runStore *ingeststore.Postgres,
	etradeReader etrade.Reader,
	queryTimeout time.Duration,
	maxRangeWidth int64,
) *AdminHandler {
	if queryTimeout <= 0 {
		queryTimeout = defaultAdminTimeout
	}
	if maxRangeWidth <= 0 {
		maxRangeWidth = admin.MaxManualRangeWidth
	}
	return &AdminHandler{
		store:         store,
		runStore:      runStore,
		etradeReader:  etradeReader,
		timeout:       queryTimeout,
		maxRangeWidth: maxRangeWidth,
	}
}

// Register mounts the admin routes on an already-authenticated group.
func (h *AdminHandler) Register(g fiber.Router) {
	g.Get("/me", h.Me)
	g.Get("/overview", h.Overview)
	g.Get("/companies", h.ListCompanies)
	g.Get("/companies/:id", h.Company)
	g.Get("/companies/:id/source-records", h.CompanySourceRecords)
	g.Get("/claims", h.ListClaims)
	g.Get("/conflicts", h.ListConflicts)
	g.Get("/sources", h.ListSources)
	g.Get("/sources/:source/status", h.SourceStatus)
	g.Get("/sources/:source/runs", h.SourceRuns)
	g.Post("/sources/:source/commands", h.CreateCommand)
	g.Post("/sources/:source/ranges", h.CreateRange)
	g.Patch("/sources/:source/ranges/:id", h.UpdateRange)
	g.Delete("/sources/:source/ranges/:id", h.DeleteRange)
	g.Post("/sources/:source/survey", h.CreateSurvey)
	g.Get("/commands", h.ListCommands)
}

func (h *AdminHandler) withTimeout(c *fiber.Ctx) (context.Context, context.CancelFunc) {
	return context.WithTimeout(c.UserContext(), h.timeout)
}

func (h *AdminHandler) fail(c *fiber.Ctx, status int, title, detail string) error {
	return c.Status(status).JSON(ErrorResponse{
		Type:     "https://hubel.dev/errors/" + strings.ToLower(strings.ReplaceAll(title, " ", "-")),
		Title:    title,
		Status:   status,
		Detail:   detail,
		Instance: c.Path(),
	})
}

func (h *AdminHandler) failErr(c *fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return h.fail(c, http.StatusServiceUnavailable, "Service Unavailable", "The admin query timed out; retry.")
	case errors.Is(err, admin.ErrNotFound):
		return h.fail(c, http.StatusNotFound, "Not Found", "The requested resource does not exist.")
	case errors.Is(err, admin.ErrNotCrawler):
		return h.fail(c, http.StatusBadRequest, "Not a crawler", "Only page and api sources with a control row can be controlled.")
	case errors.Is(err, admin.ErrInvalidRange):
		return h.fail(c, http.StatusBadRequest, "Invalid range", err.Error())
	case errors.Is(err, admin.ErrRangeExists):
		return h.fail(c, http.StatusConflict, "Range already exists", "A range with that name already exists.")
	case errors.Is(err, admin.ErrUnsupportedCommand):
		return h.fail(c, http.StatusBadRequest, "Unsupported command", err.Error())
	default:
		log.Error().Err(err).Str("path", c.Path()).Msg("admin request failed")
		return h.fail(c, http.StatusInternalServerError, "Internal Server Error", "The admin request failed.")
	}
}

func pagination(c *fiber.Ctx) (page, perPage int) {
	page, _ = strconv.Atoi(c.Query("page", "1"))
	perPage, _ = strconv.Atoi(c.Query("per_page", strconv.Itoa(defaultAdminPageSize)))
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = defaultAdminPageSize
	}
	if perPage > maxAdminPageSize {
		perPage = maxAdminPageSize
	}
	return page, perPage
}

type pageMeta struct {
	Page    int   `json:"page"`
	PerPage int   `json:"per_page"`
	Total   int64 `json:"total"`
}

// Me confirms the session and returns the admin identity.
func (h *AdminHandler) Me(c *fiber.Ctx) error {
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return h.fail(c, http.StatusUnauthorized, "Unauthorized", "Authentication required")
	}
	return c.JSON(fiber.Map{"data": fiber.Map{
		"user_id":     identity.UserID,
		"email":       identity.Email,
		"roles":       identity.Roles,
		"permissions": identity.Permissions,
	}})
}

type overviewResponse struct {
	admin.Overview
	Sources []admin.CrawlerSource `json:"sources"`
}

// Overview returns coverage counters and crawler summaries.
func (h *AdminHandler) Overview(c *fiber.Ctx) error {
	ctx, cancel := h.withTimeout(c)
	defer cancel()

	overview, err := h.store.Overview(ctx)
	if err != nil {
		return h.failErr(c, err)
	}
	sources, err := h.store.ListCrawlerSources(ctx)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{"data": overviewResponse{Overview: overview, Sources: sources}})
}

// ListCompanies pages the company explorer.
func (h *AdminHandler) ListCompanies(c *fiber.Ctx) error {
	ctx, cancel := h.withTimeout(c)
	defer cancel()

	page, perPage := pagination(c)
	filter := admin.CompanyFilter{
		Query:          strings.TrimSpace(c.Query("q")),
		Source:         c.Query("source"),
		Status:         c.Query("status"),
		OpenConflict:   c.Query("conflict") == "open",
		IncludeMerged:  c.Query("include_merged") == "true",
		IncludeDeleted: c.Query("include_deleted") == "true",
		Page:           page,
		PerPage:        perPage,
		Sort:           c.Query("sort", "updated"),
	}
	if raw := c.Query("claimed"); raw == "true" || raw == "false" {
		claimed := raw == "true"
		filter.Claimed = &claimed
	}

	items, total, err := h.store.ListCompanies(ctx, filter)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{
		"data": items,
		"meta": pageMeta{Page: page, PerPage: perPage, Total: total},
	})
}

// Company returns one canonical company with its provenance and review state.
func (h *AdminHandler) Company(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Company ID", "Company ID must be a valid UUID")
	}
	ctx, cancel := h.withTimeout(c)
	defer cancel()

	detail, err := h.store.Company(ctx, id)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{"data": detail})
}

// CompanySourceRecords pages raw source payloads for one company.
func (h *AdminHandler) CompanySourceRecords(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Company ID", "Company ID must be a valid UUID")
	}
	ctx, cancel := h.withTimeout(c)
	defer cancel()
	page, perPage := pagination(c)

	records, total, err := h.store.CompanySourceRecords(ctx, id, page, perPage)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{
		"data": records,
		"meta": pageMeta{Page: page, PerPage: perPage, Total: total},
	})
}

// ListClaims pages claims by status.
func (h *AdminHandler) ListClaims(c *fiber.Ctx) error {
	status := c.Query("status")
	switch status {
	case "", "pending", "approved", "rejected", "revoked":
	default:
		return h.fail(c, http.StatusBadRequest, "Invalid Status", "status must be pending, approved, rejected, or revoked")
	}
	ctx, cancel := h.withTimeout(c)
	defer cancel()
	page, perPage := pagination(c)

	items, total, err := h.store.ListClaims(ctx, status, page, perPage)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{
		"data": items,
		"meta": pageMeta{Page: page, PerPage: perPage, Total: total},
	})
}

// ListConflicts pages read-only field conflicts.
func (h *AdminHandler) ListConflicts(c *fiber.Ctx) error {
	status := c.Query("status", "open")
	if status != "open" && status != "resolved" && status != "" {
		return h.fail(c, http.StatusBadRequest, "Invalid Status", "status must be open or resolved")
	}
	ctx, cancel := h.withTimeout(c)
	defer cancel()
	page, perPage := pagination(c)

	items, total, err := h.store.ListConflicts(ctx, status, c.Query("field"), c.Query("source"), page, perPage)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{
		"data": items,
		"meta": pageMeta{Page: page, PerPage: perPage, Total: total},
	})
}

// ListSources returns crawler sources only.
func (h *AdminHandler) ListSources(c *fiber.Ctx) error {
	ctx, cancel := h.withTimeout(c)
	defer cancel()

	items, err := h.store.ListCrawlerSources(ctx)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{"data": items})
}

type controlView struct {
	DesiredState string    `json:"desired_state"`
	Version      int64     `json:"version"`
	Note         string    `json:"note"`
	UpdatedBy    string    `json:"updated_by"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type todayView struct {
	HTTPRequests int64 `json:"http_requests"`
	Budget       int64 `json:"budget"`
}

type sourceStatusResponse struct {
	Source              string                 `json:"source"`
	DisplayName         string                 `json:"display_name"`
	Kind                string                 `json:"kind"`
	TrustRank           int                    `json:"trust_rank"`
	Enabled             bool                   `json:"enabled"`
	SupportsRetry       bool                   `json:"supports_retry"`
	SupportsReindex     bool                   `json:"supports_reindex"`
	Control             controlView            `json:"control"`
	Worker              *admin.WorkerView      `json:"worker,omitempty"`
	Today               todayView              `json:"today"`
	Queue               any                    `json:"queue"`
	ThroughputPerSecond float64                `json:"throughput_per_second"`
	ETA                 *time.Time             `json:"eta"`
	RecentErrors        any                    `json:"recent_errors"`
	Ranges              any                    `json:"ranges"`
	LatestRun           *ingeststore.RunStatus `json:"latest_run"`
	Commands            []admin.Command        `json:"commands"`
}

type pageQueue struct {
	Queued  int64 `json:"queued"`
	Running int64 `json:"running"`
	Failed  int64 `json:"failed"`
	Skipped int64 `json:"skipped"`
}

// SourceStatus assembles the unified crawler status. It branches on the
// registry kind and uses store readers, never a Source implementation.
func (h *AdminHandler) SourceStatus(c *fiber.Ctx) error {
	source := c.Params("source")
	ctx, cancel := h.withTimeout(c)
	defer cancel()

	item, err := h.store.GetCrawlerSource(ctx, source)
	if err != nil {
		return h.failErr(c, err)
	}
	commands, _, err := h.store.ListCommands(ctx, source, "", 1, 20)
	if err != nil {
		return h.failErr(c, err)
	}

	resp := sourceStatusResponse{
		Source:          item.Source,
		DisplayName:     item.DisplayName,
		Kind:            item.Kind,
		TrustRank:       item.TrustRank,
		Enabled:         item.Enabled,
		SupportsRetry:   item.SupportsRetry,
		SupportsReindex: item.SupportsReindex,
		Control: controlView{
			DesiredState: item.DesiredState,
			Version:      item.ControlVersion,
			Note:         item.ControlNote,
			UpdatedBy:    item.ControlUpdatedBy,
			UpdatedAt:    item.ControlUpdatedAt,
		},
		Worker:    item.Worker,
		Today:     todayView{HTTPRequests: item.TodayHTTPRequests, Budget: item.DailyBudget},
		Ranges:    []any{},
		Commands:  commands,
		LatestRun: nil,
		ETA:       nil,
	}

	switch item.Kind {
	case "api":
		if h.etradeReader == nil {
			return h.fail(c, http.StatusServiceUnavailable, "Service Unavailable", "eTrade status reader is not configured")
		}
		status, serr := h.etradeReader.Status(ctx)
		if serr != nil {
			return h.failErr(c, serr)
		}
		resp.Queue = status.Queue
		resp.ThroughputPerSecond = status.ThroughputPerSecond
		resp.RecentErrors = status.RecentErrors
		resp.Ranges = status.Ranges
		resp.ETA = nil
	case "page":
		if h.runStore == nil {
			return h.fail(c, http.StatusServiceUnavailable, "Service Unavailable", "Run store is not configured")
		}
		run, rerr := h.runStore.IncompleteRun(ctx, source)
		if rerr != nil {
			return h.failErr(c, rerr)
		}
		if run == nil {
			run, rerr = h.runStore.LatestRun(ctx, source)
			if rerr != nil {
				return h.failErr(c, rerr)
			}
		}
		queue := pageQueue{}
		if run != nil {
			status, serr := h.runStore.RunStatus(ctx, run.ID)
			if serr != nil {
				return h.failErr(c, serr)
			}
			resp.LatestRun = &status
			resp.ETA = status.ETA
			resp.ThroughputPerSecond = status.ThroughputPerSecond
			queue = pageQueue{
				Queued: status.Queued, Running: status.Running,
				Failed: status.Failed, Skipped: status.Skipped,
			}
		}
		resp.Queue = queue
	default:
		return h.fail(c, http.StatusBadRequest, "Not a crawler", "Only page and api sources have crawler status")
	}

	return c.JSON(fiber.Map{"data": resp})
}

// SourceRuns pages page-source run history. eTrade has no crawl_runs rows.
func (h *AdminHandler) SourceRuns(c *fiber.Ctx) error {
	source := c.Params("source")
	ctx, cancel := h.withTimeout(c)
	defer cancel()
	page, perPage := pagination(c)

	item, err := h.store.GetCrawlerSource(ctx, source)
	if err != nil {
		return h.failErr(c, err)
	}
	if item.Kind != "page" {
		return c.JSON(fiber.Map{
			"data": []any{},
			"meta": pageMeta{Page: page, PerPage: perPage, Total: 0},
			"note": "eTrade has no crawl_runs history; see ranges and probes in the status endpoint",
		})
	}
	if h.runStore == nil {
		return h.fail(c, http.StatusServiceUnavailable, "Service Unavailable", "Run store is not configured")
	}
	runs, total, err := h.runStore.ListRuns(ctx, source, page, perPage)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{
		"data": runs,
		"meta": pageMeta{Page: page, PerPage: perPage, Total: total},
	})
}

type commandRequest struct {
	Command string          `json:"command"`
	Args    json.RawMessage `json:"args"`
	Reason  string          `json:"reason"`
}

// CreateCommand records operator intent and returns 202 with the command row.
func (h *AdminHandler) CreateCommand(c *fiber.Ctx) error {
	source := c.Params("source")
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return h.fail(c, http.StatusUnauthorized, "Unauthorized", "Authentication required")
	}

	var req commandRequest
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Request Body", "Expected JSON with command, args, and reason")
	}
	if strings.TrimSpace(req.Command) == "" {
		return h.fail(c, http.StatusBadRequest, "Invalid Command", "command is required")
	}
	if len(req.Args) > 0 && !json.Valid(req.Args) {
		return h.fail(c, http.StatusBadRequest, "Invalid Args", "args must be valid JSON")
	}

	ctx, cancel := h.withTimeout(c)
	defer cancel()

	item, err := h.store.GetCrawlerSource(ctx, source)
	if err != nil {
		return h.failErr(c, err)
	}
	if req.Command == "start" && item.Worker != nil && item.Worker.Online && !item.Worker.EnvEnabled {
		return h.fail(c, http.StatusConflict, "Disabled by environment",
			"The crawler reports CRAWLER_ENABLED=false; remove it and restart the worker before starting.")
	}

	command, control, err := h.store.CreateCommand(ctx, source, admin.CommandInput{
		Command:     req.Command,
		Args:        req.Args,
		RequestedBy: identity.UserID,
		Note:        req.Reason,
	})
	if err != nil {
		return h.failErr(c, err)
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{
		"data": fiber.Map{"command": command, "control": control},
	})
}

// --- etrade ranges and survey -------------------------------------------------

type rangeCreateRequest struct {
	Prefix   string `json:"prefix"`
	StartTIN *int64 `json:"start_tin"`
	EndTIN   *int64 `json:"end_tin"`
	Name     string `json:"name"`
	Priority *int   `json:"priority"`
}

type rangePatchRequest struct {
	Name     *string `json:"name"`
	StartTIN *int64  `json:"start_tin"`
	EndTIN   *int64  `json:"end_tin"`
	Priority *int    `json:"priority"`
	Status   *string `json:"status"`
}

type surveyRequest struct {
	Anchors    []int64 `json:"anchors"`
	Samples    int     `json:"samples"`
	MinHitRate float64 `json:"min_hit_rate"`
	Refine     *bool   `json:"refine"`
	Seed       *bool   `json:"seed"`
}

const (
	maxSurveyAnchors   = 50
	maxSurveyAnchorTIN = int64(9_999_999_999)
	maxSurveySamples   = 500
)

// requireEtradeRangeSource keeps range endpoints scoped to the one source with
// a crawl-range concept. It writes the error response itself, so callers return
// immediately when it reports false.
func (h *AdminHandler) requireEtradeRangeSource(c *fiber.Ctx) bool {
	if c.Params("source") != "etrade" {
		_ = h.fail(c, http.StatusBadRequest, "Unsupported source", "Ranges are only supported for etrade.")
		return false
	}
	return true
}

// CreateRange inserts a manual etrade range.
func (h *AdminHandler) CreateRange(c *fiber.Ctx) error {
	if !h.requireEtradeRangeSource(c) {
		return nil
	}
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return h.fail(c, http.StatusUnauthorized, "Unauthorized", "Authentication required")
	}

	var req rangeCreateRequest
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Request Body", "Expected JSON with prefix or start_tin/end_tin.")
	}

	ctx, cancel := h.withTimeout(c)
	defer cancel()

	item, err := h.store.CreateRange(ctx, admin.RangeInput{
		Prefix:   req.Prefix,
		StartTIN: req.StartTIN,
		EndTIN:   req.EndTIN,
		Name:     req.Name,
		Priority: req.Priority,
		MaxWidth: h.maxRangeWidth,
	}, identity.UserID)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": item})
}

// UpdateRange edits name, bounds, priority, or status of a range.
func (h *AdminHandler) UpdateRange(c *fiber.Ctx) error {
	if !h.requireEtradeRangeSource(c) {
		return nil
	}
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return h.fail(c, http.StatusUnauthorized, "Unauthorized", "Authentication required")
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Range ID", "Range ID must be a valid UUID")
	}

	var req rangePatchRequest
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Request Body", "Expected JSON with the fields to change.")
	}

	ctx, cancel := h.withTimeout(c)
	defer cancel()

	item, err := h.store.UpdateRange(ctx, id, admin.RangePatch{
		Name:     req.Name,
		StartTIN: req.StartTIN,
		EndTIN:   req.EndTIN,
		Priority: req.Priority,
		Status:   req.Status,
		MaxWidth: h.maxRangeWidth,
	}, identity.UserID)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{"data": item})
}

// DeleteRange removes one range row. Probe history is kept.
func (h *AdminHandler) DeleteRange(c *fiber.Ctx) error {
	if !h.requireEtradeRangeSource(c) {
		return nil
	}
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return h.fail(c, http.StatusUnauthorized, "Unauthorized", "Authentication required")
	}
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Range ID", "Range ID must be a valid UUID")
	}

	ctx, cancel := h.withTimeout(c)
	defer cancel()

	if err := h.store.DeleteRange(ctx, id, identity.UserID); err != nil {
		return h.failErr(c, err)
	}
	return c.SendStatus(http.StatusNoContent)
}

// CreateSurvey queues a survey command for the etrade worker.
func (h *AdminHandler) CreateSurvey(c *fiber.Ctx) error {
	if !h.requireEtradeRangeSource(c) {
		return nil
	}
	identity := middleware.GetUserIdentity(c)
	if identity == nil {
		return h.fail(c, http.StatusUnauthorized, "Unauthorized", "Authentication required")
	}

	var req surveyRequest
	decoder := json.NewDecoder(bytes.NewReader(c.Body()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		return h.fail(c, http.StatusBadRequest, "Invalid Request Body", "Expected JSON with anchors and optional survey settings.")
	}
	if len(req.Anchors) > maxSurveyAnchors {
		return h.fail(c, http.StatusBadRequest, "Too many anchors",
			fmt.Sprintf("At most %d anchors per survey.", maxSurveyAnchors))
	}
	for _, anchor := range req.Anchors {
		if anchor < 0 || anchor > maxSurveyAnchorTIN {
			return h.fail(c, http.StatusBadRequest, "Invalid anchor", "Anchors must be ten-digit TIN values.")
		}
	}
	if req.Samples < 0 || req.Samples > maxSurveySamples {
		return h.fail(c, http.StatusBadRequest, "Invalid samples",
			fmt.Sprintf("samples must be between 0 and %d.", maxSurveySamples))
	}
	if req.MinHitRate < 0 || req.MinHitRate > 1 {
		return h.fail(c, http.StatusBadRequest, "Invalid hit rate", "min_hit_rate must be between 0 and 1.")
	}

	ctx, cancel := h.withTimeout(c)
	defer cancel()

	item, err := h.store.GetCrawlerSource(ctx, "etrade")
	if err != nil {
		return h.failErr(c, err)
	}
	if item.DesiredState == "running" {
		return h.fail(c, http.StatusConflict, "Crawler is running",
			"Stop the crawler before reseeding; the survey needs the etrade lock.")
	}

	args := map[string]any{}
	if len(req.Anchors) > 0 {
		args["anchors"] = req.Anchors
	}
	if req.Samples > 0 {
		args["samples"] = req.Samples
	}
	if req.MinHitRate > 0 {
		args["min_hit_rate"] = req.MinHitRate
	}
	if req.Refine != nil {
		args["refine"] = *req.Refine
	}
	if req.Seed != nil {
		args["seed"] = *req.Seed
	}
	payload, err := json.Marshal(args)
	if err != nil {
		return h.fail(c, http.StatusInternalServerError, "Internal Server Error", "Could not encode survey arguments.")
	}

	command, control, err := h.store.CreateCommand(ctx, "etrade", admin.CommandInput{
		Command:     "survey",
		Args:        payload,
		RequestedBy: identity.UserID,
	})
	if err != nil {
		return h.failErr(c, err)
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{
		"data": fiber.Map{"command": command, "control": control},
	})
}

// ListCommands pages the command journal.
func (h *AdminHandler) ListCommands(c *fiber.Ctx) error {
	ctx, cancel := h.withTimeout(c)
	defer cancel()
	page, perPage := pagination(c)

	items, total, err := h.store.ListCommands(ctx, c.Query("source"), c.Query("actor"), page, perPage)
	if err != nil {
		return h.failErr(c, err)
	}
	return c.JSON(fiber.Map{
		"data": items,
		"meta": pageMeta{Page: page, PerPage: perPage, Total: total},
	})
}
