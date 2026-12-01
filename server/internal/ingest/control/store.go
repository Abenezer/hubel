// Package control is the Postgres-backed control plane shared by the admin API
// and the crawler workers. The admin API owns operator intent; workers report
// their own state and may only perform the version-guarded completion
// transition defined here.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Desired states stored in crawl_control.
const (
	DesiredRunning = "running"
	DesiredPaused  = "paused"
	DesiredStopped = "stopped"
)

// Command names stored in crawl_commands.
const (
	CommandStart   = "start"
	CommandPause   = "pause"
	CommandStop    = "stop"
	CommandRetry   = "retry"
	CommandReindex = "reindex"
	CommandSurvey  = "survey"
	// CommandBackfillCategories rebuilds category rows from stored etrade
	// licence activity groups. It is etrade-only and runs while idle.
	CommandBackfillCategories = "backfill_categories"
)

// ErrNoControlRow is returned by Get when the source has no control row. The
// worker treats that source as stopped and logs a warning.
var ErrNoControlRow = errors.New("control: no control row for source")

// State is one crawl_control row: operator intent for a source.
type State struct {
	Source       string    `json:"source"`
	DesiredState string    `json:"desired_state"`
	Version      int64     `json:"version"`
	Note         string    `json:"note"`
	UpdatedBy    string    `json:"updated_by"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Command is one crawl_commands row.
type Command struct {
	ID          int64           `json:"id"`
	Source      string          `json:"source"`
	Command     string          `json:"command"`
	Args        json.RawMessage `json:"args"`
	RequestedBy string          `json:"requested_by"`
	RequestedAt time.Time       `json:"requested_at"`
	ConsumedAt  *time.Time      `json:"consumed_at,omitempty"`
	ConsumedBy  *string         `json:"consumed_by,omitempty"`
	Result      *string         `json:"result,omitempty"`
	Error       *string         `json:"error,omitempty"`
}

// WorkerState is one crawl_worker_state row: observed reality.
type WorkerState struct {
	Source       string     `json:"source"`
	WorkerID     string     `json:"worker_id"`
	Mode         string     `json:"mode"`
	EnvEnabled   bool       `json:"env_enabled"`
	DailyBudget  int64      `json:"daily_budget"`
	CurrentRunID *uuid.UUID `json:"current_run_id,omitempty"`
	CurrentItem  string     `json:"current_item"`
	Note         string     `json:"note"`
	LastSeen     time.Time  `json:"last_seen"`
}

// Store is the worker-facing control plane. The admin API has its own
// transactional command writer in internal/admin.
type Store interface {
	Get(ctx context.Context, source string) (State, error)
	CompleteRunGuarded(ctx context.Context, source string, expectedVersion int64, note, updatedBy string) (bool, error)
	PendingCommands(ctx context.Context, source string, commands []string, limit int) ([]Command, error)
	ClaimCommand(ctx context.Context, id int64, workerID string) (*Command, bool, error)
	FinishCommand(ctx context.Context, id int64, result, errText string) error
	Heartbeat(ctx context.Context, st WorkerState) error
	GetWorkerState(ctx context.Context, source string) (*WorkerState, error)
}

// Postgres is the shared-pool implementation of Store.
type Postgres struct {
	pool *pgxpool.Pool
}

var _ Store = (*Postgres)(nil)

// NewPostgres creates a control store over the shared pool.
func NewPostgres(pool *pgxpool.Pool) *Postgres {
	return &Postgres{pool: pool}
}

// Get reads the desired state for a source.
func (s *Postgres) Get(ctx context.Context, source string) (State, error) {
	var st State
	err := s.pool.QueryRow(ctx, `
		SELECT source, desired_state, version, note, updated_by, updated_at
		FROM crawl_control
		WHERE source = $1
	`, source).Scan(&st.Source, &st.DesiredState, &st.Version, &st.Note, &st.UpdatedBy, &st.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return State{}, ErrNoControlRow
	}
	if err != nil {
		return State{}, fmt.Errorf("control: get %q: %w", source, err)
	}
	return st, nil
}

// CompleteRunGuarded flips running intent to stopped only when the operator
// has not changed intent since the run started. It reports whether the update
// applied.
func (s *Postgres) CompleteRunGuarded(ctx context.Context, source string, expectedVersion int64, note, updatedBy string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		UPDATE crawl_control
		SET desired_state = 'stopped',
		    version = version + 1,
		    note = $3,
		    updated_by = $4,
		    updated_at = NOW()
		WHERE source = $1 AND version = $2 AND desired_state = 'running'
	`, source, expectedVersion, note, updatedBy)
	if err != nil {
		return false, fmt.Errorf("control: complete run for %q: %w", source, err)
	}
	return tag.RowsAffected() == 1, nil
}

// PendingCommands returns unconsumed commands of the given types, oldest
// first.
func (s *Postgres) PendingCommands(ctx context.Context, source string, commands []string, limit int) ([]Command, error) {
	if limit <= 0 {
		limit = 1
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, source, command, args, requested_by, requested_at,
		       consumed_at, consumed_by, result, error
		FROM crawl_commands
		WHERE source = $1 AND consumed_at IS NULL AND command = ANY($2)
		ORDER BY requested_at, id
		LIMIT $3
	`, source, commands, limit)
	if err != nil {
		return nil, fmt.Errorf("control: pending commands for %q: %w", source, err)
	}
	defer rows.Close()

	out := make([]Command, 0, limit)
	for rows.Next() {
		cmd, err := scanCommand(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, cmd)
	}
	return out, rows.Err()
}

// ClaimCommand atomically claims one command. ok is false when another worker
// already consumed it.
func (s *Postgres) ClaimCommand(ctx context.Context, id int64, workerID string) (*Command, bool, error) {
	row := s.pool.QueryRow(ctx, `
		UPDATE crawl_commands
		SET consumed_at = NOW(), consumed_by = $2, result = 'running'
		WHERE id = $1 AND consumed_at IS NULL
		RETURNING id, source, command, args, requested_by, requested_at,
		          consumed_at, consumed_by, result, error
	`, id, workerID)
	cmd, err := scanCommand(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("control: claim command %d: %w", id, err)
	}
	return &cmd, true, nil
}

// FinishCommand records the outcome of a claimed command.
func (s *Postgres) FinishCommand(ctx context.Context, id int64, result, errText string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE crawl_commands
		SET result = $2, error = NULLIF($3, '')
		WHERE id = $1
	`, id, result, errText)
	if err != nil {
		return fmt.Errorf("control: finish command %d: %w", id, err)
	}
	return nil
}

// Heartbeat upserts the worker's observed state.
func (s *Postgres) Heartbeat(ctx context.Context, st WorkerState) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO crawl_worker_state (
			source, worker_id, mode, env_enabled, daily_budget,
			current_run_id, current_item, note, last_seen
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NOW())
		ON CONFLICT (source) DO UPDATE SET
			worker_id = EXCLUDED.worker_id,
			mode = EXCLUDED.mode,
			env_enabled = EXCLUDED.env_enabled,
			daily_budget = EXCLUDED.daily_budget,
			current_run_id = EXCLUDED.current_run_id,
			current_item = EXCLUDED.current_item,
			note = EXCLUDED.note,
			last_seen = NOW()
	`, st.Source, st.WorkerID, st.Mode, st.EnvEnabled, st.DailyBudget,
		uuidParam(st.CurrentRunID), st.CurrentItem, st.Note)
	if err != nil {
		return fmt.Errorf("control: heartbeat %q: %w", st.Source, err)
	}
	return nil
}

// GetWorkerState returns the last heartbeat for a source, or nil when the
// worker has never reported.
func (s *Postgres) GetWorkerState(ctx context.Context, source string) (*WorkerState, error) {
	var (
		st       WorkerState
		runID    pgtype.UUID
		lastSeen pgtype.Timestamptz
	)
	err := s.pool.QueryRow(ctx, `
		SELECT source, worker_id, mode, env_enabled, daily_budget,
		       current_run_id, current_item, note, last_seen
		FROM crawl_worker_state
		WHERE source = $1
	`, source).Scan(&st.Source, &st.WorkerID, &st.Mode, &st.EnvEnabled, &st.DailyBudget,
		&runID, &st.CurrentItem, &st.Note, &lastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("control: worker state %q: %w", source, err)
	}
	if runID.Valid {
		id := uuid.UUID(runID.Bytes)
		st.CurrentRunID = &id
	}
	if lastSeen.Valid {
		st.LastSeen = lastSeen.Time
	}
	return &st, nil
}

// rowScanner is satisfied by pgx.Row and pgx.Rows.
type rowScanner interface {
	Scan(dest ...any) error
}

func scanCommand(row rowScanner) (Command, error) {
	var (
		cmd        Command
		consumedAt pgtype.Timestamptz
		consumedBy pgtype.Text
		result     pgtype.Text
		errText    pgtype.Text
	)
	if err := row.Scan(&cmd.ID, &cmd.Source, &cmd.Command, &cmd.Args, &cmd.RequestedBy,
		&cmd.RequestedAt, &consumedAt, &consumedBy, &result, &errText); err != nil {
		return Command{}, err
	}
	if consumedAt.Valid {
		t := consumedAt.Time
		cmd.ConsumedAt = &t
	}
	if consumedBy.Valid {
		v := consumedBy.String
		cmd.ConsumedBy = &v
	}
	if result.Valid {
		v := result.String
		cmd.Result = &v
	}
	if errText.Valid {
		v := errText.String
		cmd.Error = &v
	}
	return cmd, nil
}

func uuidParam(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return *id
}
