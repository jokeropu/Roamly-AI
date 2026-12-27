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
)

// EventChannel is the PostgreSQL notification channel for new run events.
const EventChannel = "run_events"

const maxActiveRuns = 2

type User struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type Trip struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	RequestText string    `json:"request_text"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Run struct {
	ID       string          `json:"id"`
	TripID   string          `json:"trip_id"`
	Status   string          `json:"status"`
	Question json.RawMessage `json:"question"`
	Error    *string         `json:"error"`
	JobID    *int64          `json:"-"`
}

type PlanVersion struct {
	ID        string          `json:"id"`
	Version   int             `json:"version"`
	Plan      json.RawMessage `json:"plan"`
	CreatedAt time.Time       `json:"created_at"`
}

type TripDetail struct {
	Trip Trip         `json:"trip"`
	Run  *Run         `json:"run"`
	Plan *PlanVersion `json:"plan"`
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

func (s *Store) UpsertUser(ctx context.Context, subject, email, name string) (User, error) {
	var u User
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO users (subject, email, name) VALUES ($1, $2, $3)
		ON CONFLICT (subject) DO UPDATE SET email = EXCLUDED.email, name = EXCLUDED.name
		RETURNING id, email, name`, subject, email, name).Scan(&u.ID, &u.Email, &u.Name)
	return u, err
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
	var u User
	err := s.Pool.QueryRow(ctx, `
		SELECT u.id, u.email, u.name FROM sessions s JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.expires_at > now()`, hash).Scan(&u.ID, &u.Email, &u.Name)
	return u, missing(err)
}

func (s *Store) DeleteSession(ctx context.Context, hash []byte) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hash)
	return err
}

func (s *Store) CreateTrip(ctx context.Context, userID, title, text string, perDay int, enqueue Enqueue) (tripID, runID string, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// Locking the user makes the two limits exact when requests arrive together.
		if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
			return err
		}
		var active, today int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FILTER (WHERE r.status IN ('queued','running')),
			       count(*) FILTER (WHERE r.created_at > now() - interval '1 day')
			FROM runs r JOIN trips t ON t.id = r.trip_id WHERE t.user_id = $1`, userID).Scan(&active, &today); err != nil {
			return err
		}
		if active >= maxActiveRuns {
			return ErrBusy
		}
		if today >= perDay {
			return ErrLimit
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

func queue(ctx context.Context, tx pgx.Tx, runID string, enqueue Enqueue) error {
	job, err := enqueue(ctx, tx, runID)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE runs SET job_id = $2 WHERE id = $1`, runID, job)
	return err
}

const tripCols = `t.id, t.title, t.request_text, t.status, t.created_at, t.updated_at`

func (s *Store) ListTrips(ctx context.Context, userID string) ([]Trip, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+tripCols+` FROM trips t WHERE t.user_id = $1 ORDER BY t.created_at DESC LIMIT 100`, userID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Trip, error) {
		var t Trip
		err := r.Scan(&t.ID, &t.Title, &t.RequestText, &t.Status, &t.CreatedAt, &t.UpdatedAt)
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
		Scan(&t.ID, &t.Title, &t.RequestText, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return d, missing(err)
	}
	var r Run
	err = s.Pool.QueryRow(ctx, `SELECT id, trip_id, status, question, error FROM runs WHERE trip_id = $1 ORDER BY created_at DESC LIMIT 1`, tripID).
		Scan(&r.ID, &r.TripID, &r.Status, &r.Question, &r.Error)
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
	return d, nil
}

func (s *Store) DeleteTrip(ctx context.Context, userID, tripID string) error {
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
}

func (s *Store) StartRun(ctx context.Context, runID string) (RunInput, error) {
	var in RunInput
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT t.id, t.request_text, r.status FROM runs r JOIN trips t ON t.id = r.trip_id WHERE r.id = $1 FOR UPDATE OF r`, runID).
			Scan(&in.TripID, &in.RequestText, &in.Status); err != nil {
			return missing(err)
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
		if _, err := tx.Exec(ctx, `
			UPDATE trips SET status = $2, title = coalesce(nullif($3, ''), title), updated_at = now() WHERE id = $1`,
			tripID, r.TripStatus, r.Title); err != nil {
			return err
		}
		return appendEvent(ctx, tx, runID, r.Event, r.Data)
	})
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
		if _, err := tx.Exec(ctx, `UPDATE trips SET status = 'cancelled', updated_at = now() WHERE id = $1`, tripID); err != nil {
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
