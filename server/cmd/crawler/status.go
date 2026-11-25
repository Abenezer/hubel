package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"hubel/server/internal/ingest"
	"hubel/server/internal/ingest/pagecrawl"
	ingeststore "hubel/server/internal/ingest/store"
)

func cmdStatus(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("status", deps)
	source := fs.String("source", "", "source registry name")
	runFlag := fs.String("run", "", "run id (defaults to the latest run)")
	jsonOut := fs.Bool("json", false, "print the status as indented JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source == "" {
		return usagef("status requires --source")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, pagecrawl.Options{Now: deps.Now}, statusNeeds)
	if err != nil {
		return err
	}
	defer closeRuntime()

	src, err := resolveSource(rt, *source)
	if err != nil {
		return err
	}

	// Sources with local state (probes/ranges) report without a crawl run.
	if sourceReporter, ok := src.(ingest.SourceReporter); ok {
		status, err := sourceReporter.SourceStatus(ctx)
		if err != nil {
			return fmt.Errorf("status for source %s: %w", *source, err)
		}
		if *jsonOut {
			return writeJSON(deps.Out, status)
		}
		return writeStatusText(deps.Out, status)
	}

	reporter, ok := src.(ingest.Reporter)
	if !ok {
		return usagef("source %q does not support status", *source)
	}

	runID, err := resolveRunID(ctx, rt, *source, *runFlag)
	if err != nil {
		return err
	}
	status, err := reporter.Status(ctx, runID)
	if err != nil {
		if errors.Is(err, ingest.ErrRunSourceMismatch) {
			return usagef("%v", err)
		}
		return fmt.Errorf("status for run %s: %w", runID, err)
	}

	if *jsonOut {
		return writeJSON(deps.Out, status)
	}
	return writeStatusText(deps.Out, status)
}

func cmdRetry(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("retry", deps)
	source := fs.String("source", "", "source registry name")
	runFlag := fs.String("run", "", "run id (defaults to the latest run)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source == "" {
		return usagef("retry requires --source")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, pagecrawl.Options{Now: deps.Now}, retryNeeds)
	if err != nil {
		return err
	}
	defer closeRuntime()

	src, err := resolveSource(rt, *source)
	if err != nil {
		return err
	}

	if sourceRetrier, ok := src.(ingest.SourceRetrier); ok {
		requeued, err := sourceRetrier.SourceRetry(ctx)
		if err != nil {
			return fmt.Errorf("retry source %s: %w", *source, err)
		}
		_, err = fmt.Fprintf(deps.Out, "requeued %d due TIN(s) for source %s\n", requeued, *source)
		return err
	}

	retryer, ok := src.(ingest.Retryer)
	if !ok {
		return usagef("source %q does not support retry", *source)
	}

	runID, err := resolveRunID(ctx, rt, *source, *runFlag)
	if err != nil {
		return err
	}
	reset, err := retryer.Retry(ctx, runID)
	if err != nil {
		if errors.Is(err, ingest.ErrRunSourceMismatch) || errors.Is(err, ingest.ErrRunNotRetryable) {
			return usagef("%v", err)
		}
		return fmt.Errorf("retry run %s: %w", runID, err)
	}

	_, err = fmt.Fprintf(deps.Out, "reset %d failed item(s) for run %s\n", reset, runID)
	return err
}

func cmdReindex(ctx context.Context, args []string, deps cliDeps) error {
	fs := newFlagSet("reindex", deps)
	source := fs.String("source", "", "source registry name")
	limit := fs.Int("limit", 0, "maximum businesses to reindex (0 = all)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *source == "" {
		return usagef("reindex requires --source")
	}
	if *limit < 0 {
		return usagef("reindex: --limit must not be negative")
	}

	cfg, err := loadConfig(deps)
	if err != nil {
		return err
	}
	rt, closeRuntime, err := openRuntime(ctx, deps, cfg, pagecrawl.Options{Now: deps.Now}, reindexNeeds)
	if err != nil {
		return err
	}
	defer closeRuntime()

	if _, err := resolveSource(rt, *source); err != nil {
		return err
	}
	if rt.Reindex == nil {
		return fmt.Errorf("reindex is not configured for source %q", *source)
	}

	count, err := rt.Reindex(ctx, *source, *limit)
	if err != nil {
		return fmt.Errorf("reindex source %q: %w", *source, err)
	}
	_, err = fmt.Fprintf(deps.Out, "reindexed %d business(es) for source %s\n", count, *source)
	return err
}

func resolveRunID(ctx context.Context, rt *cliRuntime, source, raw string) (uuid.UUID, error) {
	if raw != "" {
		runID, err := uuid.Parse(raw)
		if err != nil {
			return uuid.Nil, usagef("invalid --run id %q", raw)
		}
		return runID, nil
	}
	if rt.LatestRun == nil {
		return uuid.Nil, fmt.Errorf("latest run lookup is not configured for source %q", source)
	}
	run, err := rt.LatestRun(ctx, source)
	if err != nil {
		return uuid.Nil, fmt.Errorf("latest run for source %q: %w", source, err)
	}
	if run == nil {
		return uuid.Nil, fmt.Errorf("no run found for source %q", source)
	}
	return run.ID, nil
}

func writeJSON(w io.Writer, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("encode status: %w", err)
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}

func writeStatusText(w io.Writer, value any) error {
	switch status := value.(type) {
	case ingeststore.RunStatus:
		return printRunStatus(w, status)
	case *ingeststore.RunStatus:
		if status == nil {
			return fmt.Errorf("status is empty")
		}
		return printRunStatus(w, *status)
	default:
		// A source may report a different shape; print it rather than losing it.
		return writeJSON(w, value)
	}
}

func printRunStatus(w io.Writer, status ingeststore.RunStatus) error {
	var b strings.Builder

	fmt.Fprintf(&b, "run %s  source %s  status %s\n", status.Run.ID, status.Run.Source, status.Run.Status)
	fmt.Fprintf(&b, "started %s  last heartbeat %s\n",
		formatTime(status.StartedAt), formatTime(status.LastHeartbeatAt))
	fmt.Fprintf(&b, "queued %d  running %d  failed %d  skipped %d\n",
		status.Queued, status.Running, status.Failed, status.Skipped)
	fmt.Fprintf(&b, "index %d  detail %d  new %d  updated %d  skipped records %d  invalid %d\n",
		status.Counters.IndexDone,
		status.Counters.DetailDone,
		status.Counters.New,
		status.Counters.Updated,
		status.Counters.Skipped,
		status.Counters.Invalid,
	)
	fmt.Fprintf(&b, "requests %d  errors %d  throughput %.2f/s",
		status.Counters.Requests, status.Counters.Errors, status.ThroughputPerSecond)
	if status.ETA != nil {
		fmt.Fprintf(&b, "  eta %s", status.ETA.UTC().Format(time.RFC3339))
	}
	b.WriteString("\n")

	if len(status.Errors) > 0 {
		b.WriteString("top errors:\n")
		messages := make([]string, 0, len(status.Errors))
		for message := range status.Errors {
			messages = append(messages, message)
		}
		sort.Slice(messages, func(i, j int) bool {
			if status.Errors[messages[i]] != status.Errors[messages[j]] {
				return status.Errors[messages[i]] > status.Errors[messages[j]]
			}
			return messages[i] < messages[j]
		})
		for _, message := range messages {
			fmt.Fprintf(&b, "  %d  %s\n", status.Errors[message], message)
		}
	}

	_, err := io.WriteString(w, b.String())
	return err
}

func formatTime(value time.Time) string {
	if value.IsZero() {
		return "-"
	}
	return value.UTC().Format(time.RFC3339)
}
