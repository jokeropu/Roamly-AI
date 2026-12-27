package runs

import (
	"context"

	"github.com/riverqueue/river"

	"github.com/jokeropu/roamly-ai/backend/internal/agentclient"
)

type ForgetArgs struct {
	RunID string `json:"run_id"`
}

func (ForgetArgs) Kind() string { return "forget_run" }

// ForgetWorker deletes what the agent service saved for a run whose trip is gone.
type ForgetWorker struct {
	river.WorkerDefaults[ForgetArgs]
	Agents *agentclient.Client
}

func (w *ForgetWorker) Work(ctx context.Context, job *river.Job[ForgetArgs]) error {
	return w.Agents.Forget(ctx, job.Args.RunID)
}
