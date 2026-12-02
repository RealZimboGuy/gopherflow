package engine

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

const (
	defaultStatsFlushInterval = 60 * time.Second
	defaultStatsRetention     = 7 * 24 * time.Hour
	heartbeatInterval         = 30 * time.Second
	statsCleanupInterval      = time.Hour
)

var (
	errNoExecutorRepo = errors.New("executor repository not configured")
	errNoStatsRepo    = errors.New("executor stats repository not configured")
)

// statsFlushInterval is how often this node writes an executor_stats row.
// Values that do not parse or fall outside 1s..60s fall back to 60s: the
// executors page charts per minute and expects at least one row a minute.
func statsFlushInterval() time.Duration {
	d, err := time.ParseDuration(config.GetSystemSettingString(config.ENGINE_STATS_FLUSH_INTERVAL))
	if err != nil || d < time.Second || d > time.Minute {
		return defaultStatsFlushInterval
	}
	return d
}

// statsRetention is how long executor_stats rows are kept.
// Non-positive values fall back to 7 days.
func statsRetention() time.Duration {
	days := config.GetSystemSettingInteger(config.ENGINE_STATS_RETENTION_DAYS)
	if days <= 0 {
		return defaultStatsRetention
	}
	return time.Duration(days) * 24 * time.Hour
}

// heartbeat records that this node is alive along with its current load.
func (wm *WorkflowManager) heartbeat(now time.Time) error {
	if wm.executorRepo == nil {
		return errNoExecutorRepo
	}
	return wm.executorRepo.UpdateHeartbeat(wm.executorID, now, wm.stats.Busy(), len(workflowQueue))
}

// flushStats writes the counters gathered since the previous flush as one
// executor_stats row. Idle intervals still write a row. If the write fails
// the counters for that interval are dropped.
func (wm *WorkflowManager) flushStats(now time.Time) error {
	if wm.statsRepo == nil {
		return errNoStatsRepo
	}
	snap := wm.stats.Snapshot()
	return wm.statsRepo.Save(&domain.ExecutorStat{
		ExecutorID:   wm.executorID,
		Bucket:       now.UTC().Truncate(time.Second),
		RunsFinished: snap.RunsFinished,
		Errors:       snap.Errors,
		Retries:      snap.Retries,
		Repairs:      snap.Repairs,
		BusyWorkers:  snap.PeakBusy,
		QueueDepth:   len(workflowQueue),
	})
}

// cleanupStats deletes executor_stats rows older than the retention period.
func (wm *WorkflowManager) cleanupStats(now time.Time) error {
	if wm.statsRepo == nil {
		return errNoStatsRepo
	}
	deleted, err := wm.statsRepo.DeleteOlderThan(now.Add(-statsRetention()))
	if err == nil && deleted > 0 {
		slog.Debug("Deleted old executor stats", "rows", deleted)
	}
	return err
}

// startBackgroundLoops runs the heartbeat and stats loops until ctx is
// cancelled. Failures are logged and never stop the loops. The returned
// channel is closed once both loops have exited.
func (wm *WorkflowManager) startBackgroundLoops(ctx context.Context, heartbeatEvery, flushEvery, cleanupEvery time.Duration) <-chan struct{} {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		wm.heartbeatLoop(ctx, heartbeatEvery)
	}()
	go func() {
		defer wg.Done()
		wm.statsLoop(ctx, flushEvery, cleanupEvery)
	}()
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}

func (wm *WorkflowManager) heartbeatLoop(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := wm.heartbeat(time.Now()); err != nil {
				slog.Error("Failed to update executor heartbeat", "executor_id", wm.executorID, "error", err)
			}
		}
	}
}

func (wm *WorkflowManager) statsLoop(ctx context.Context, flushEvery, cleanupEvery time.Duration) {
	flush := time.NewTicker(flushEvery)
	defer flush.Stop()
	cleanup := time.NewTicker(cleanupEvery)
	defer cleanup.Stop()

	wm.runCleanupStats()
	for {
		select {
		case <-ctx.Done():
			return
		case <-flush.C:
			if err := wm.flushStats(time.Now()); err != nil {
				slog.Error("Failed to write executor stats", "executor_id", wm.executorID, "error", err)
			}
		case <-cleanup.C:
			wm.runCleanupStats()
		}
	}
}

func (wm *WorkflowManager) runCleanupStats() {
	if err := wm.cleanupStats(time.Now()); err != nil {
		slog.Error("Failed to delete old executor stats", "error", err)
	}
}
