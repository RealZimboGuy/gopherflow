package engine

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

// Worker runs workflows from workflowQueue until ctx is cancelled or the queue is closed. Cancelling ctx stops
// it taking new work; a workflow it is already running carries on with a context that is not cancelled, so the
// current state finishes and its result is saved. started and done, when set, are called with the workflow id
// before and after each run; done is also called for a workflow taken off the queue but not run because
// ctx was cancelled.
func Worker(ctx context.Context, id int, executorID int64, workflowRepository WorkflowRepo, workflowActionRepository WorkflowActionRepo, workflowQueue <-chan core.Workflow, stats *StatsCollector, started, done func(workflowID int64)) {
	runCtx := context.WithoutCancel(ctx)
	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "Worker shutting down", "worker_id", id)
			return

		case wf, ok := <-workflowQueue:
			if !ok {
				slog.InfoContext(ctx, "Workflow queue closed", "worker_id", id)
				return
			}
			workflowID := wf.GetWorkflowData().ID
			if ctx.Err() != nil {
				// Shutting down: leave it claimed; the drain hands it back to the poller.
				if done != nil {
					done(workflowID)
				}
				slog.InfoContext(ctx, "Worker shutting down", "worker_id", id)
				return
			}

			slog.InfoContext(ctx, "Worker starting workflow", "worker_id", id)
			if started != nil {
				started(workflowID)
			}
			RunWorkflow(runCtx, wf, workflowRepository, workflowActionRepository, executorID, strconv.Itoa(id), stats)
			if done != nil {
				done(workflowID)
			}
			slog.InfoContext(ctx, "Worker finished workflow", "worker_id", id)
		}
	}
}
