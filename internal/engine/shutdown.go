package engine

import (
	"context"
	"log/slog"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

// releaseBatch is how many held rows one shutdown hands back.
const releaseBatch = 1000

// bgStopWait bounds how long the drain waits for the heartbeat and stats loops to stop.
const bgStopWait = 5 * time.Second

// Done is closed once the engine has stopped: polling has ended, running workflows have finished their state
// (or the shutdown timeout passed), and claimed workflows that never started have been handed back.
func (wm *WorkflowManager) Done() <-chan struct{} {
	return wm.done
}

// startWorkers starts n workers on the manager's queue. ctx is the engine context: cancelling it stops the
// workers taking new work.
func (wm *WorkflowManager) startWorkers(ctx context.Context, n int) {
	for i := 0; i < n; i++ {
		workerContext := context.WithValue(ctx, core.CtxKeyWorkerId, i)
		wm.workers.Add(1)
		go func(i int) {
			defer wm.workers.Done()
			Worker(workerContext, i, wm.executorID, wm.WorkflowRepo, wm.WorkflowActionRepo, wm.queue, wm.stats, wm.markRunning, wm.finishRun)
		}(i)
	}
}

func (wm *WorkflowManager) markRunning(id int64) {
	wm.runningMu.Lock()
	defer wm.runningMu.Unlock()
	if wm.running == nil {
		wm.running = map[int64]struct{}{}
	}
	wm.running[id] = struct{}{}
}

// finishRun is called when a worker is done with a workflow, whether it ran it or not.
func (wm *WorkflowManager) finishRun(id int64) {
	wm.runningMu.Lock()
	delete(wm.running, id)
	wm.runningMu.Unlock()
	wm.unhold(id)
}

func (wm *WorkflowManager) isRunning(id int64) bool {
	wm.runningMu.Lock()
	defer wm.runningMu.Unlock()
	_, ok := wm.running[id]
	return ok
}

// drain runs once the engine context is cancelled. It waits up to ENGINE_SHUTDOWN_TIMEOUT for running
// workflows to finish their current state, hands back every workflow this node claimed but is not running
// (so other nodes pick them up now rather than after the stuck-workflow repair), waits briefly for the
// heartbeat and stats loops, and closes Done(). Workflows still running after the timeout are left for the
// repair service.
func (wm *WorkflowManager) drain() {
	defer close(wm.done)
	timeout := durationSetting(config.ENGINE_SHUTDOWN_TIMEOUT, 30*time.Second)
	slog.Info("Engine stopping: waiting for running workflows", "timeout", timeout.String())

	finished := make(chan struct{})
	go func() {
		wm.workers.Wait()
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(timeout):
		slog.Warn("Shutdown timeout reached with workflows still running; the repair service will recover them", "timeout", timeout.String())
	}

	wm.releaseUnstarted()

	if wm.bgDone != nil {
		select {
		case <-wm.bgDone:
		case <-time.After(bgStopWait):
		}
	}
	slog.Info("Engine stopped")
}

// releaseUnstarted empties the queue and hands back every workflow this executor holds that no worker is
// running.
func (wm *WorkflowManager) releaseUnstarted() {
	for {
		select {
		case wf := <-wm.queue:
			wm.unhold(wf.GetWorkflowData().ID)
			continue
		default:
		}
		break
	}
	if wm.executorID == 0 {
		return
	}
	held, err := wm.WorkflowRepo.FindHeldByExecutor(wm.executorID, wm.now().Add(time.Minute), releaseBatch)
	if err != nil {
		slog.Error("Shutdown: could not list claimed workflows", "error", err)
		return
	}
	if held == nil {
		return
	}
	released := 0
	for _, wf := range *held {
		if wm.isRunning(wf.ID) {
			continue
		}
		if wm.WorkflowRepo.ReleaseHeldWorkflow(wf.ID, wm.executorID, wf.Modified) {
			released++
		}
	}
	if released > 0 {
		slog.Info("Shutdown: handed back claimed workflows that had not started", "count", released)
	}
}
