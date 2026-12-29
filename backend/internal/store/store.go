// Package store holds every product query. Queries made for a user always filter by owner.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("state has changed")
	ErrBusy     = errors.New("too many trips are being planned")
	ErrLimit    = errors.New("daily planning limit reached")
	ErrAppLimit = errors.New("daily limit for all users reached")
)

// EventChannel is the PostgreSQL notification channel for new run events.
const EventChannel = "run_events"

const maxActiveRuns = 2

type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	// Confirmed is true once the person has shown that the email is theirs.
	Confirmed   bool `json:"confirmed"`
	HasPassword bool `json:"has_password"`
	HasGoogle   bool `json:"has_google"`
}

type Trip struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	RequestText string    `json:"request_text"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	// ApprovedVersion is the plan the traveller last approved. A newer version may still be waiting for a decision.
	ApprovedVersion *int `json:"approved_version"`
}

type Run struct {
	ID       string          `json:"id"`
	TripID   string          `json:"trip_id"`
	Status   string          `json:"status"`
	Question json.RawMessage `json:"question"`
	Error    *string         `json:"error"`
	Change   *string         `json:"change"`
	JobID    *int64          `json:"-"`
}

type PlanVersion struct {
	ID        string          `json:"id"`
	Version   int             `json:"version"`
	Plan      json.RawMessage `json:"plan"`
	CreatedAt time.Time       `json:"created_at"`
}

// VersionInfo describes a plan without its contents.
type VersionInfo struct {
	ID        string    `json:"id"`
	Version   int       `json:"version"`
	Change    *string   `json:"change"`
	CreatedAt time.Time `json:"created_at"`
}

type TripDetail struct {
	Trip     Trip          `json:"trip"`
	Run      *Run          `json:"run"`
	Plan     *PlanVersion  `json:"plan"`
	Versions []VersionInfo `json:"versions"`
	Share    *Share        `json:"share"`
}

// Limits apply to the last 24 hours.
type Limits struct {
	Runs          int // plans and changes for one user
	ModelCalls    int // for one user
	AllModelCalls int // for all users together, which protects the owner's model keys
}

type Event struct {
	Seq       int             `json:"seq"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"created_at"`
}

// Enqueue adds a job in the caller's transaction and returns its ID.
type Enqueue func(ctx context.Context, tx pgx.Tx, runID string) (int64, error)

type Store struct{ Pool *pgxpool.Pool }

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (s *Store) CreateSession(ctx context.Context, hash []byte, userID string, ttl time.Duration) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, $3)`,
		hash, userID, time.Now().Add(ttl))
	return err
}

func (s *Store) SessionUser(ctx context.Context, hash []byte) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `
		SELECT `+userColumns+` FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, hash))
}

func (s *Store) DeleteSession(ctx context.Context, hash []byte) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}

func (s *Store) CreateTrip(ctx context.Context, userID, title, text string, limits Limits, enqueue Enqueue) (tripID, runID string, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := checkLimits(ctx, tx, userID, limits); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO trips (user_id, title, request_text, status) VALUES ($1, $2, $3, 'planning') RETURNING id`,
			userID, title, text).Scan(&tripID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO runs (trip_id, status) VALUES ($1, 'queued') RETURNING id`, tripID).Scan(&runID); err != nil {
			return err
		}
		return queue(ctx, tx, runID, enqueue)
	})
	return
}

// checkLimits stops a user from starting more work than is allowed. Locking the user keeps the counts right when
// requests arrive together. The limit for all users is checked without a lock, so it can be passed by a few calls.
func checkLimits(ctx context.Context, tx pgx.Tx, userID string, l Limits) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		return err
	}
	var active, runs, calls, all int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE r.status IN ('queued','running')),
		       count(*) FILTER (WHERE r.created_at > now() - interval '1 day'),
		       coalesce(sum((r.usage->>'model_calls')::int) FILTER (WHERE r.created_at > now() - interval '1 day'), 0),
		       (SELECT coalesce(sum((usage->>'model_calls')::int), 0) FROM runs WHERE created_at > now() - interval '1 day')
		FROM runs r JOIN trips t ON t.id = r.trip_id WHERE t.user_id = $1`, userID).Scan(&active, &runs, &calls, &all); err != nil {
		return err
	}
	switch {
	case active >= maxActiveRuns:
		return ErrBusy
	case runs >= l.Runs || calls >= l.ModelCalls:
		return ErrLimit
	case all >= l.AllModelCalls:
		return ErrAppLimit
	}
	return nil
}

// Busy reports whether a job runs, waits or is due soon. A job that is retried much later can wait for the next visitor.
func (s *Store) Busy(ctx context.Context) (busy bool, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM river_job WHERE state IN ('available', 'pending', 'running')
		    OR (state IN ('retryable', 'scheduled') AND scheduled_at < now() + interval '10 minutes'))`).Scan(&busy)
	return
}

// Usage is how much of the daily allowance a user has spent.
func (s *Store) Usage(ctx context.Context, userID string) (runs, modelCalls int, err error) {
	err = s.Pool.QueryRow(ctx, `
		SELECT count(*), coalesce(sum((r.usage->>'model_calls')::int), 0) FROM runs r JOIN trips t ON t.id = r.trip_id
		WHERE t.user_id = $1 AND r.created_at > now() - interval '1 day'`, userID).Scan(&runs, &modelCalls)
	return
}

func queue(ctx context.Context, tx pgx.Tx, runID string, enqueue Enqueue) error {
	job, err := enqueue(ctx, tx, runID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE runs SET job_id = $2 WHERE id = $1`, runID, job)
	return err
}

const tripCols = `t.id, t.title, t.request_text, t.status, t.approved_version, t.created_at, t.updated_at`

func (s *Store) ListTrips(ctx context.Context, userID string) ([]Trip, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+tripCols+` FROM trips t WHERE t.user_id = $1 ORDER BY t.created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Trip, error) {
		var t Trip
		err := r.Scan(&t.ID, &t.Title, &t.RequestText, &t.Status, &t.ApprovedVersion, &t.CreatedAt, &t.UpdatedAt)
		return t, err
	})
	if out == nil {
		out = []Trip{}
	}
	return out, err
}

func (s *Store) TripDetail(ctx context.Context, userID, tripID string) (TripDetail, error) {
	var d TripDetail
	t := &d.Trip
	err := s.Pool.QueryRow(ctx, `SELECT `+tripCols+` FROM trips t WHERE t.id = $1 AND t.user_id = $2`, tripID, userID).
		Scan(&t.ID, &t.Title, &t.RequestText, &t.Status, &t.ApprovedVersion, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return d, missing(err)
	}
	var r Run
	err = s.Pool.QueryRow(ctx, `SELECT id, trip_id, status, question, error, change FROM runs WHERE trip_id = $1 ORDER BY created_at DESC LIMIT 1`, tripID).
		Scan(&r.ID, &r.TripID, &r.Status, &r.Question, &r.Error, &r.Change)
	if err == nil {
		d.Run = &r
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	var p PlanVersion
	err = s.Pool.QueryRow(ctx, `SELECT id, version, plan, created_at FROM plan_versions WHERE trip_id = $1 ORDER BY version DESC LIMIT 1`, tripID).
		Scan(&p.ID, &p.Version, &p.Plan, &p.CreatedAt)
	if err == nil {
		d.Plan = &p
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return d, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT p.id, p.version, r.change, p.created_at FROM plan_versions p JOIN runs r ON r.id = p.run_id
		WHERE p.trip_id = $1 ORDER BY p.version DESC`, tripID)
	if err != nil {
		return d, err
	}
	d.Versions, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (VersionInfo, error) {
		var v VersionInfo
		err := r.Scan(&v.ID, &v.Version, &v.Change, &v.CreatedAt)
		return v, err
	})
	if err != nil {
		return d, err
	}
	var sh Share
	err = s.Pool.QueryRow(ctx, `SELECT s.token, p.version FROM shares s JOIN plan_versions p ON p.id = s.plan_id WHERE s.trip_id = $1`, tripID).
		Scan(&sh.Token, &sh.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, nil
	}
	d.Share = &sh
	return d, err
}

func (s *Store) Plan(ctx context.Context, userID, planID string) (PlanVersion, error) {
	var p PlanVersion
	err := s.Pool.QueryRow(ctx, `
		SELECT p.id, p.version, p.plan, p.created_at FROM plan_versions p JOIN trips t ON t.id = p.trip_id
		WHERE p.id = $1 AND t.user_id = $2`, planID, userID).Scan(&p.ID, &p.Version, &p.Plan, &p.CreatedAt)
	return p, missing(err)
}

type decidable struct {
	tripID, status string
	version        int
	approved       *int
}

// lockPlan finds a plan the user owns and locks its trip. It refuses while a run is still working on the trip.
func lockPlan(ctx context.Context, tx pgx.Tx, userID, planID string) (d decidable, err error) {
	err = tx.QueryRow(ctx, `
		SELECT t.id, t.status, p.version, t.approved_version FROM plan_versions p JOIN trips t ON t.id = p.trip_id
		WHERE p.id = $1 AND t.user_id = $2 FOR UPDATE OF t`, planID, userID).Scan(&d.tripID, &d.status, &d.version, &d.approved)
	if err != nil {
		return d, missing(err)
	}
	// A separate query sees runs that were saved while this one waited for the lock.
	var active bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM runs WHERE trip_id = $1 AND status IN ('queued','running','waiting'))`, d.tripID).Scan(&active)
	if err == nil && active {
		err = ErrConflict
	}
	return d, err
}

func decide(ctx context.Context, tx pgx.Tx, planID, userID, action string, change *string) error {
	_, err := tx.Exec(ctx, `INSERT INTO decisions (plan_id, user_id, action, change) VALUES ($1, $2, $3, $4)`, planID, userID, action, change)
	return err
}

// Approve records that the traveller accepts this exact version. Approving it again changes nothing.
func (s *Store) Approve(ctx context.Context, userID, planID string) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		d, err := lockPlan(ctx, tx, userID, planID)
		if err != nil {
			return err
		}
		if d.status == "approved" && d.approved != nil && *d.approved == d.version {
			return nil
		}
		if _, err := tx.Exec(ctx, `UPDATE trips SET status = 'approved', approved_version = $2, updated_at = now() WHERE id = $1`, d.tripID, d.version); err != nil {
			return err
		}
		return decide(ctx, tx, planID, userID, "approve", nil)
	})
}

// Revise starts a run that makes a new version from this one. The version itself never changes.
func (s *Store) Revise(ctx context.Context, userID, planID, change string, limits Limits, enqueue Enqueue) (runID string, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// The user is locked before the trip here and in CreateTrip, so two requests cannot block each other.
		limitErr := checkLimits(ctx, tx, userID, limits)
		d, err := lockPlan(ctx, tx, userID, planID)
		if err != nil {
			return err
		}
		if limitErr != nil {
			return limitErr
		}
		if err := decide(ctx, tx, planID, userID, "revise", &change); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO runs (trip_id, status, base_plan_id, change, previous_status) VALUES ($1, 'queued', $2, $3, $4) RETURNING id`,
			d.tripID, planID, change, d.status).Scan(&runID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE trips SET status = 'planning', updated_at = now() WHERE id = $1`, d.tripID); err != nil {
			return err
		}
		return queue(ctx, tx, runID, enqueue)
	})
	return
}

// Forget arranges for the agent service to delete what it saved for these runs, in the caller's transaction.
type Forget func(ctx context.Context, tx pgx.Tx, runIDs []string) error

func (s *Store) DeleteTrip(ctx context.Context, userID, tripID string, forget Forget) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var active bool
		err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM runs r WHERE r.trip_id = t.id AND r.status IN ('queued','running'))
			FROM trips t WHERE t.id = $1 AND t.user_id = $2 FOR UPDATE`, tripID, userID).Scan(&active)
		if err != nil {
			return missing(err)
		}
		if active {
			return ErrConflict
		}
		rows, err := tx.Query(ctx, `SELECT id::text FROM runs WHERE trip_id = $1`, tripID)
		if err != nil {
			return err
		}
		runIDs, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if err := forget(ctx, tx, runIDs); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM trips WHERE id = $1`, tripID)
		return err
	})
}

// AnswerQuestion moves a waiting run back to the queue. Only the first answer to a question succeeds.
func (s *Store) AnswerQuestion(ctx context.Context, userID, tripID, questionID, answer string, enqueue Enqueue) (string, error) {
	var runID string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var status string
		var current *string
		err := tx.QueryRow(ctx, `
			SELECT r.id, r.status, r.question->>'id' FROM runs r JOIN trips t ON t.id = r.trip_id
			WHERE t.id = $1 AND t.user_id = $2 ORDER BY r.created_at DESC LIMIT 1 FOR UPDATE OF r`, tripID, userID).
			Scan(&runID, &status, &current)
		if err != nil {
			return missing(err)
		}
		if status != "waiting" || current == nil || *current != questionID {
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE runs SET status = 'queued', question = NULL, updated_at = now() WHERE id = $1`, runID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE trips SET status = 'planning', updated_at = now() WHERE id = $1`, tripID); err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]string{"text": answer})
		if err := appendEvent(ctx, tx, runID, "user.answer", data); err != nil {
			return err
		}
		return queue(ctx, tx, runID, enqueue)
	})
	return runID, err
}

func (s *Store) RunOwned(ctx context.Context, userID, runID string) (Run, error) {
	var r Run
	err := s.Pool.QueryRow(ctx, `
		SELECT r.id, r.trip_id, r.status, r.question, r.error, r.job_id FROM runs r JOIN trips t ON t.id = r.trip_id
		WHERE r.id = $1 AND t.user_id = $2`, runID, userID).Scan(&r.ID, &r.TripID, &r.Status, &r.Question, &r.Error, &r.JobID)
	return r, missing(err)
}

func (s *Store) EventsAfter(ctx context.Context, runID string, after int) ([]Event, error) {
	rows, err := s.Pool.Query(ctx, `SELECT seq, type, data, created_at FROM run_events WHERE run_id = $1 AND seq > $2 ORDER BY seq LIMIT 500`, runID, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Event, error) {
		var e Event
		err := r.Scan(&e.Seq, &e.Type, &e.Data, &e.CreatedAt)
		return e, err
	})
}

// appendEvent numbers an event. The UPDATE locks the run, so numbers have no gaps or repeats.
func appendEvent(ctx context.Context, tx pgx.Tx, runID, typ string, data []byte) error {
	var seq int
	if err := tx.QueryRow(ctx, `UPDATE runs SET last_seq = last_seq + 1, updated_at = now() WHERE id = $1 RETURNING last_seq`, runID).Scan(&seq); err != nil {
		return missing(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO run_events (run_id, seq, type, data) VALUES ($1, $2, $3, $4)`, runID, seq, typ, data); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, EventChannel, runID)
	return err
}

// RunInput is what the worker needs to start or continue a run.
type RunInput struct {
	TripID      string
	RequestText string
	Status      string
	BaseRunID   *string // the run that made the plan being changed
	Change      *string
	Preferences Preferences
}

func (s *Store) StartRun(ctx context.Context, runID string) (RunInput, error) {
	var in RunInput
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var userID string
		if err := tx.QueryRow(ctx, `
			SELECT t.id, t.user_id, t.request_text, r.status, p.run_id, r.change FROM runs r JOIN trips t ON t.id = r.trip_id
			LEFT JOIN plan_versions p ON p.id = r.base_plan_id WHERE r.id = $1 FOR UPDATE OF r`, runID).
			Scan(&in.TripID, &userID, &in.RequestText, &in.Status, &in.BaseRunID, &in.Change); err != nil {
			return missing(err)
		}
		var err error
		if in.Preferences, err = preferences(ctx, tx, userID); err != nil {
			return err
		}
		if in.Status == "queued" {
			in.Status = "running"
			_, err := tx.Exec(ctx, `UPDATE runs SET status = 'running', updated_at = now() WHERE id = $1`, runID)
			return err
		}
		return nil
	})
	return in, err
}

// Progress records an event for a run that is still going.
func (s *Store) Progress(ctx context.Context, runID, typ string, data json.RawMessage) error {
	return s.whileRunning(ctx, runID, func(tx pgx.Tx, _ string) error {
		return appendEvent(ctx, tx, runID, typ, data)
	})
}

// SaveUsage keeps the model use of a run that has not finished, so a failed run still counts towards the limits.
func (s *Store) SaveUsage(ctx context.Context, runID string, usage json.RawMessage) error {
	return s.whileRunning(ctx, runID, func(tx pgx.Tx, _ string) error {
		_, err := tx.Exec(ctx, `UPDATE runs SET usage = $2 WHERE id = $1`, runID, usage)
		return err
	})
}

func (s *Store) whileRunning(ctx context.Context, runID string, fn func(tx pgx.Tx, tripID string) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var tripID, status string
		if err := tx.QueryRow(ctx, `SELECT trip_id, status FROM runs WHERE id = $1 FOR UPDATE`, runID).Scan(&tripID, &status); err != nil {
			return missing(err)
		}
		if status != "running" && status != "queued" {
			return ErrConflict
		}
		return fn(tx, tripID)
	})
}

// Result is how an agent run ended, or why it paused.
type Result struct {
	RunStatus  string
	TripStatus string
	Event      string
	Data       json.RawMessage // sent to the browser
	Title      string
	Question   json.RawMessage
	Plan       json.RawMessage
	Error      *string
	Usage      json.RawMessage
}

func nullJSON(b json.RawMessage) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

// Finish records the result, plan and final event together, so a reader never sees half of them.
func (s *Store) Finish(ctx context.Context, runID string, r Result) error {
	return s.whileRunning(ctx, runID, func(tx pgx.Tx, tripID string) error {
		if len(r.Plan) > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO plan_versions (trip_id, run_id, version, plan)
				SELECT $1, $2, coalesce(max(version), 0) + 1, $3 FROM plan_versions WHERE trip_id = $1`,
				tripID, runID, r.Plan); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET status = $2, question = $3, error = $4, usage = coalesce($5, usage), updated_at = now() WHERE id = $1`,
			runID, r.RunStatus, nullJSON(r.Question), r.Error, nullJSON(r.Usage)); err != nil {
			return err
		}
		status := r.TripStatus
		if status == "failed" || status == "refused" {
			if err := statusBefore(ctx, tx, runID, &status); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE trips SET status = $2, title = coalesce(nullif($3, ''), title), updated_at = now() WHERE id = $1`,
			tripID, status, r.Title); err != nil {
			return err
		}
		return appendEvent(ctx, tx, runID, r.Event, r.Data)
	})
}

// statusBefore replaces status with the one the trip had before a change, because its earlier plan still stands.
func statusBefore(ctx context.Context, tx pgx.Tx, runID string, status *string) error {
	return tx.QueryRow(ctx, `SELECT coalesce(previous_status, $2) FROM runs WHERE id = $1`, runID, *status).Scan(status)
}

// CancelRun stops a queued, running or waiting run.
func (s *Store) CancelRun(ctx context.Context, userID, runID string, cancelJob func(ctx context.Context, tx pgx.Tx, jobID int64) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var tripID, status string
		var job *int64
		err := tx.QueryRow(ctx, `
			SELECT t.id, r.status, r.job_id FROM runs r JOIN trips t ON t.id = r.trip_id
			WHERE r.id = $1 AND t.user_id = $2 FOR UPDATE OF r`, runID, userID).Scan(&tripID, &status, &job)
		if err != nil {
			return missing(err)
		}
		switch status {
		case "queued", "running", "waiting":
		default:
			return ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE runs SET status = 'cancelled', question = NULL, updated_at = now() WHERE id = $1`, runID); err != nil {
			return err
		}
		tripStatus := "cancelled"
		if err := statusBefore(ctx, tx, runID, &tripStatus); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE trips SET status = $2, updated_at = now() WHERE id = $1`, tripID, tripStatus); err != nil {
			return err
		}
		if err := appendEvent(ctx, tx, runID, "run.cancelled", []byte(`{}`)); err != nil {
			return err
		}
		if job != nil && status != "waiting" {
			return cancelJob(ctx, tx, *job)
		}
		return nil
	})
}
