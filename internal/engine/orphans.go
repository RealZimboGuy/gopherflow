package engine

import (
	"context"
	"log/slog"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// An orphan is a workflow whose row says this node holds it while this node is
// not running it and does not have it queued. It happens when a write fails
// part-way through a run, or a claim reaches the database but the node sees an
// error. The repair service never frees such a row, because this node is alive.
// The node knows exactly what it has in flight, so it releases the rest itself.

const orphanBatch = 100

func (wm *WorkflowManager) hold(id int64) {
	wm.inFlightMu.Lock()
	defer wm.inFlightMu.Unlock()
	if wm.inFlight == nil {
		wm.inFlight = map[int64]struct{}{}
	}
	wm.inFlight[id] = struct{}{}
}

func (wm *WorkflowManager) unhold(id int64) {
	wm.inFlightMu.Lock()
	defer wm.inFlightMu.Unlock()
	delete(wm.inFlight, id)
	delete(wm.lowInFlight, id)
}

// markLow records that a held workflow is low priority, so it counts against the low-priority cap until it
// is unheld.
func (wm *WorkflowManager) markLow(id int64) {
	wm.inFlightMu.Lock()
	defer wm.inFlightMu.Unlock()
	if wm.lowInFlight == nil {
		wm.lowInFlight = map[int64]struct{}{}
	}
	wm.lowInFlight[id] = struct{}{}
}

// lowHeld is the number of low-priority workflows this node has claimed and not yet finished.
func (wm *WorkflowManager) lowHeld() int {
	wm.inFlightMu.Lock()
	defer wm.inFlightMu.Unlock()
	return len(wm.lowInFlight)
}

func (wm *WorkflowManager) holding(id int64) bool {
	wm.inFlightMu.Lock()
	defer wm.inFlightMu.Unlock()
	_, ok := wm.inFlight[id]
	return ok
}

func (wm *WorkflowManager) now() time.Time {
	if wm.clock != nil {
		return wm.clock.Now()
	}
	return time.Now()
}

func durationSetting(key string, fallback time.Duration) time.Duration {
	d, err := time.ParseDuration(config.GetSystemSettingString(key))
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func (wm *WorkflowManager) orphanLoop(ctx context.Context) {
	if wm.executorID == 0 {
		return // not registered: no row can carry this node's id
	}
	ticker := time.NewTicker(durationSetting(config.ENGINE_ORPHAN_WORKFLOWS_INTERVAL, time.Minute))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			wm.releaseOrphans(ctx, durationSetting(config.ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER, 5*time.Minute))
		}
	}
}

// releaseOrphans hands back workflows this node holds on paper, has not touched
// for releaseAfter, and is not running. It returns how many it released.
func (wm *WorkflowManager) releaseOrphans(ctx context.Context, releaseAfter time.Duration) int {
	held, err := wm.WorkflowRepo.FindHeldByExecutor(wm.executorID, wm.now().Add(-releaseAfter), orphanBatch)
	if err != nil {
		slog.ErrorContext(ctx, "Error finding orphaned workflows", "error", err)
		return 0
	}
	if held == nil {
		return 0
	}
	released := 0
	for _, wf := range *held {
		// Checked after the query: a claim is recorded in memory before it is written,
		// so anything claimed before the query ran is already known here.
		if wm.holding(wf.ID) {
			continue
		}
		// Guarded by modified, so a run that finished in the meantime is left alone.
		if !wm.WorkflowRepo.ReleaseHeldWorkflow(wf.ID, wm.executorID, wf.Modified) {
			continue
		}
		released++
		wm.stats.Repair()
		slog.WarnContext(ctx, "Released orphaned workflow", "workflow_id", wf.ID, "status", wf.Status, "state", wf.State)
		_, _ = wm.WorkflowActionRepo.Save(&domain.WorkflowAction{
			WorkflowID:     wf.ID,
			ExecutorID:     wm.executorID,
			ExecutionCount: 1,
			Type:           "REPAIRED",
			Name:           "REPAIRED",
			Text:           "Released: its executor held it as " + wf.Status + " but was not running it",
			DateTime:       time.Now(),
		})
	}
	if released > 0 {
		wm.Wakeup()
	}
	return released
}
