// Package runs queues agent runs and turns agent output into saved state.
package runs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel/attribute"

	"github.com/jokeropu/roamly-ai/backend/internal/agentclient"
	"github.com/jokeropu/roamly-ai/backend/internal/store"
	"github.com/jokeropu/roamly-ai/backend/internal/tracing"
)

const (
	maxAttempts = 4
	jobTimeout  = 5 * time.Minute
)

type Args struct {
	RunID      string `json:"run_id"`
	QuestionID string `json:"question_id,omitempty"`
	Answer     string `json:"answer,omitempty"`
	// Trace is the request that queued the run, so both appear in one trace.
	Trace string `json:"trace,omitempty"`
}

func (Args) Kind() string { return "agent_run" }

type Worker struct {
	river.WorkerDefaults[Args]
	Store  *store.Store
	Agents *agentclient.Client
	// RetryAfter is the wait before the second attempt. Later waits are 4 and 9 times as long.
	RetryAfter time.Duration
}

func (w *Worker) Timeout(*river.Job[Args]) time.Duration { return jobTimeout }

func (w *Worker) NextRetry(job *river.Job[Args]) time.Time {
	return time.Now().Add(time.Duration(job.Attempt*job.Attempt) * w.RetryAfter)
}

// permanent is an agent failure that a retry cannot fix.
type permanent struct{ message string }

func (p permanent) Error() string { return p.message }

func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) (err error) {
	id := job.Args.RunID
	ctx, span := tracing.Span(tracing.Continue(ctx, job.Args.Trace), "plan trip", attribute.String("roamly.run_id", id), attribute.Int("roamly.attempt", job.Attempt),
		attribute.Int64("roamly.waited_ms", time.Since(job.ScheduledAt).Milliseconds()))
	defer func() { tracing.End(span, err) }()
	log := slog.With("run_id", id, "attempt", job.Attempt, "trace_id", tracing.ID(ctx))
	in, err := w.Store.StartRun(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return river.JobCancel(err)
	}
	if err != nil {
		return err
	}
	if in.Status != "running" {
		return nil // cancelled, or finished by an earlier attempt
	}
	req := agentclient.Request{RequestText: in.RequestText, Preferences: wishes(in.Preferences)}
	if in.BaseRunID != nil && in.Change != nil {
		req.Revise = &agentclient.Revise{BaseRunID: *in.BaseRunID, Change: *in.Change}
	}
	if job.Args.QuestionID != "" {
		req.Resume = &agentclient.Resume{QuestionID: job.Args.QuestionID, Answer: job.Args.Answer}
	}
	finished := false
	msg := "Planning could not be completed. Please try again in a few minutes."
	err = w.Agents.Execute(ctx, id, req, func(ev agentclient.Event) error {
		if ev.Type == "run.usage" {
			return w.Store.SaveUsage(ctx, id, ev.Data)
		}
		if ev.Type == "run.problem" { // why this attempt is about to fail, in words for the traveller
			var d struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(ev.Data, &d) == nil && d.Message != "" {
				msg = d.Message
			}
			return nil
		}
		res, err := result(ev)
		if err != nil {
			return err
		}
		if res == nil {
			return w.Store.Progress(ctx, id, ev.Type, ev.Data)
		}
		finished = true
		return w.Store.Finish(ctx, id, *res)
	})
	if finished && err == nil {
		log.Info("run finished")
		return nil
	}
	if err == nil {
		err = errors.New("agent service ended without a result")
	}
	if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
		return river.JobCancel(err) // the run was cancelled or deleted meanwhile
	}

	// The job context may have expired, so record the outcome with a fresh one.
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var perm permanent
	isPerm := errors.As(err, &perm)
	if !isPerm && job.Attempt < job.MaxAttempts {
		log.Warn("run will be retried", "error", err)
		_ = w.Store.Progress(save, id, "run.retrying", json.RawMessage(`{}`))
		return err
	}
	log.Error("run failed", "error", err)
	if isPerm {
		msg = perm.message
	}
	data, _ := json.Marshal(map[string]string{"message": msg})
	if ferr := w.Store.Finish(save, id, store.Result{RunStatus: "failed", TripStatus: "failed", Event: "run.failed", Data: data, Error: &msg}); ferr != nil && !errors.Is(ferr, store.ErrConflict) {
		return errors.Join(err, ferr)
	}
	return river.JobCancel(err)
}

// wishes puts saved preferences into words, or returns nil when there are none.
func wishes(p store.Preferences) *agentclient.Preferences {
	if p == (store.Preferences{}) {
		return nil
	}
	out := &agentclient.Preferences{HomeCity: p.HomeCity, Needs: []string{}}
	spending := map[string]string{"low": "low-cost", "medium": "mid-range", "high": "high-end"}[p.BudgetStyle]
	for _, f := range [][2]string{{"Diet", p.Diet}, {"Pace", p.Pace}, {"Spending", spending}, {"Other needs", p.Needs}} {
		if f[1] != "" {
			out.Needs = append(out.Needs, f[0]+": "+f[1])
		}
	}
	return out
}

// result maps a closing agent event to saved state, or returns nil for a progress event.
func result(ev agentclient.Event) (*store.Result, error) {
	var d struct {
		Title    string          `json:"title"`
		Plan     json.RawMessage `json:"plan"`
		Question json.RawMessage `json:"question"`
		Message  string          `json:"message"`
		Usage    json.RawMessage `json:"usage"`
	}
	switch ev.Type {
	case "plan.ready", "run.waiting", "run.refused", "run.error":
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			return nil, fmt.Errorf("bad %s event: %w", ev.Type, err)
		}
	default:
		return nil, nil
	}
	switch ev.Type {
	case "plan.ready":
		if len(d.Plan) == 0 {
			return nil, errors.New("plan.ready has no plan")
		}
		// The browser loads the plan itself, so the event stays small.
		return &store.Result{RunStatus: "succeeded", TripStatus: "draft", Event: ev.Type, Data: json.RawMessage(`{}`), Title: d.Title, Plan: d.Plan, Usage: d.Usage}, nil
	case "run.waiting":
		if len(d.Question) == 0 {
			return nil, errors.New("run.waiting has no question")
		}
		return &store.Result{RunStatus: "waiting", TripStatus: "needs_input", Event: ev.Type, Data: d.Question, Question: d.Question, Usage: d.Usage}, nil
	case "run.refused":
		data, _ := json.Marshal(map[string]string{"message": d.Message})
		return &store.Result{RunStatus: "refused", TripStatus: "refused", Event: ev.Type, Data: data, Error: &d.Message, Usage: d.Usage}, nil
	}
	return nil, permanent{d.Message} // run.error
}

// Queue inserts and cancels jobs inside a store transaction.
type Queue struct {
	Client *river.Client[pgx.Tx]
	// ForgetAfter lets a run that was just stopped finish writing before its saved work is deleted.
	ForgetAfter time.Duration
}

func (q Queue) Enqueue(questionID, answer string) store.Enqueue {
	return func(ctx context.Context, tx pgx.Tx, runID string) (int64, error) {
		res, err := q.Client.InsertTx(ctx, tx, Args{RunID: runID, QuestionID: questionID, Answer: answer, Trace: tracing.Parent(ctx)}, &river.InsertOpts{MaxAttempts: maxAttempts})
		if err != nil {
			return 0, err
		}
		return res.Job.ID, nil
	}
}

// Forget queues the deletion, so it still happens when the agent service is down at that moment.
func (q Queue) Forget(ctx context.Context, tx pgx.Tx, runIDs []string) error {
	for _, id := range runIDs {
		if _, err := q.Client.InsertTx(ctx, tx, ForgetArgs{RunID: id}, &river.InsertOpts{ScheduledAt: time.Now().Add(q.ForgetAfter)}); err != nil {
			return err
		}
	}
	return nil
}

func (q Queue) Cancel(ctx context.Context, tx pgx.Tx, jobID int64) error {
	_, err := q.Client.JobCancelTx(ctx, tx, jobID)
	if errors.Is(err, river.ErrNotFound) {
		return nil
	}
	return err
}
