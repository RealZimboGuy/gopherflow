package engine

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// fakeStatsRepo records every call and can be told to fail Save.
type fakeStatsRepo struct {
	mu        sync.Mutex
	saved     []domain.ExecutorStat
	saveErr   error
	cutoffs   []time.Time
	saveCalls int
}

func (f *fakeStatsRepo) Save(s *domain.ExecutorStat) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveCalls++
	if f.saveErr != nil {
		return f.saveErr
	}
	f.saved = append(f.saved, *s)
	return nil
}
func (f *fakeStatsRepo) FindSince(_ []int64, _ time.Time) ([]domain.ExecutorStat, error) {
	return nil, nil
}
func (f *fakeStatsRepo) SumRunsByExecutor(_ []int64) (map[int64]int64, error) { return nil, nil }
func (f *fakeStatsRepo) DeleteOlderThan(cutoff time.Time) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cutoffs = append(f.cutoffs, cutoff)
	return 0, nil
}
func (f *fakeStatsRepo) setSaveErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.saveErr = err
}
func (f *fakeStatsRepo) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.saveCalls
}

type heartbeatCall struct {
	id          int64
	ts          time.Time
	busy, queue int
}

// recordingExecutorRepo returns a MockExecutorRepo whose heartbeats are recorded.
func recordingExecutorRepo() (*MockExecutorRepo, func() []heartbeatCall) {
	var mu sync.Mutex
	var calls []heartbeatCall
	repo := &MockExecutorRepo{
		UpdateHeartbeatFunc: func(id int64, ts time.Time, busy int, queue int) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, heartbeatCall{id, ts, busy, queue})
			return nil
		},
	}
	return repo, func() []heartbeatCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]heartbeatCall(nil), calls...)
	}
}

// withQueue installs a workflow queue holding n items for the duration of the test.
func withQueue(t *testing.T, capacity, n int) {
	t.Helper()
	prev := workflowQueue
	workflowQueue = make(chan core.Workflow, capacity)
	for i := 0; i < n; i++ {
		workflowQueue <- &MockWorkflow{}
	}
	t.Cleanup(func() { workflowQueue = prev })
}

func TestStatsSettingsDefaults(t *testing.T) {
	t.Run("unset", func(t *testing.T) {
		t.Setenv(config.ENGINE_STATS_FLUSH_INTERVAL, "")
		t.Setenv(config.ENGINE_STATS_RETENTION_DAYS, "")
		if got := statsFlushInterval(); got != 60*time.Second {
			t.Errorf("statsFlushInterval() = %v, want 60s", got)
		}
		if got := statsRetention(); got != 7*24*time.Hour {
			t.Errorf("statsRetention() = %v, want 7 days", got)
		}
	})
	for _, v := range []string{"0", "-3"} {
		t.Run("retention "+v, func(t *testing.T) {
			t.Setenv(config.ENGINE_STATS_RETENTION_DAYS, v)
			if got := statsRetention(); got != 7*24*time.Hour {
				t.Errorf("statsRetention() = %v, want 7 days", got)
			}
		})
	}
	t.Run("retention 30", func(t *testing.T) {
		t.Setenv(config.ENGINE_STATS_RETENTION_DAYS, "30")
		if got := statsRetention(); got != 30*24*time.Hour {
			t.Errorf("statsRetention() = %v, want 30 days", got)
		}
	})
	for _, v := range []string{"garbage", "10ms", "61s", "5m"} {
		t.Run("flush "+v, func(t *testing.T) {
			t.Setenv(config.ENGINE_STATS_FLUSH_INTERVAL, v)
			if got := statsFlushInterval(); got != 60*time.Second {
				t.Errorf("statsFlushInterval() = %v, want 60s", got)
			}
		})
	}
	t.Run("flush 60s", func(t *testing.T) {
		t.Setenv(config.ENGINE_STATS_FLUSH_INTERVAL, "1m")
		if got := statsFlushInterval(); got != 60*time.Second {
			t.Errorf("statsFlushInterval() = %v, want 60s", got)
		}
	})
	t.Run("flush 2s", func(t *testing.T) {
		t.Setenv(config.ENGINE_STATS_FLUSH_INTERVAL, "2s")
		if got := statsFlushInterval(); got != 2*time.Second {
			t.Errorf("statsFlushInterval() = %v, want 2s", got)
		}
	})
}

func TestFlushStatsWritesRow(t *testing.T) {
	withQueue(t, 10, 4)
	repo := &fakeStatsRepo{}
	wm := NewWorkflowManager(nil, nil, nil, repo, nil, nil, nil)
	wm.executorID = 9

	wm.stats.RunStarted()
	wm.stats.RunStarted()
	wm.stats.RunFinished()
	wm.stats.RunFinished()
	wm.stats.Error()

	loc := time.FixedZone("UTC+2", 2*60*60)
	now := time.Date(2026, 12, 2, 14, 30, 15, 987654321, loc)
	if err := wm.flushStats(now); err != nil {
		t.Fatalf("flushStats: %v", err)
	}
	if err := wm.flushStats(now.Add(time.Minute)); err != nil {
		t.Fatalf("second flushStats: %v", err)
	}

	if len(repo.saved) != 2 {
		t.Fatalf("saved %d rows, want 2", len(repo.saved))
	}
	want := domain.ExecutorStat{
		ExecutorID:   9,
		Bucket:       time.Date(2026, 12, 2, 12, 30, 15, 0, time.UTC),
		RunsFinished: 2,
		Errors:       1,
		BusyWorkers:  2,
		QueueDepth:   4,
	}
	if got := repo.saved[0]; got != want {
		t.Errorf("first row = %+v, want %+v", got, want)
	}
	idle := domain.ExecutorStat{
		ExecutorID: 9,
		Bucket:     time.Date(2026, 12, 2, 12, 31, 15, 0, time.UTC),
		QueueDepth: 4,
	}
	if got := repo.saved[1]; got != idle {
		t.Errorf("idle row = %+v, want %+v", got, idle)
	}
}

func TestFlushStatsSurvivesRepoError(t *testing.T) {
	withQueue(t, 10, 0)
	repo := &fakeStatsRepo{saveErr: errors.New("db down")}
	wm := NewWorkflowManager(nil, nil, nil, repo, nil, nil, nil)
	wm.executorID = 3

	wm.stats.RunStarted()
	wm.stats.RunFinished()
	wm.stats.Error()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if err := wm.flushStats(now); err == nil {
		t.Fatal("flushStats returned nil, want the repo error")
	}

	repo.setSaveErr(nil)
	wm.stats.RunStarted()
	wm.stats.RunFinished()
	if err := wm.flushStats(now.Add(time.Minute)); err != nil {
		t.Fatalf("flushStats after recovery: %v", err)
	}
	if len(repo.saved) != 1 {
		t.Fatalf("saved %d rows, want 1", len(repo.saved))
	}
	if got := repo.saved[0]; got.RunsFinished != 1 || got.Errors != 0 {
		t.Errorf("row after recovery = %+v, want RunsFinished 1 and Errors 0", got)
	}
}

func TestFlushAndHeartbeatWithNilReposDoNotPanic(t *testing.T) {
	wm := NewWorkflowManager(nil, nil, nil, nil, nil, nil, nil)
	now := time.Now()
	if err := wm.flushStats(now); err == nil {
		t.Error("flushStats with nil stats repo returned nil, want an error")
	}
	if err := wm.cleanupStats(now); err == nil {
		t.Error("cleanupStats with nil stats repo returned nil, want an error")
	}
	if err := wm.heartbeat(now); err == nil {
		t.Error("heartbeat with nil executor repo returned nil, want an error")
	}
}

func TestHeartbeatReportsBusyAndQueue(t *testing.T) {
	withQueue(t, 10, 5)
	execRepo, calls := recordingExecutorRepo()
	wm := NewWorkflowManager(nil, nil, execRepo, nil, nil, nil, nil)
	wm.executorID = 11

	wm.stats.RunStarted()
	wm.stats.RunStarted()
	wm.stats.RunStarted()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if err := wm.heartbeat(now); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}

	got := calls()
	want := []heartbeatCall{{id: 11, ts: now, busy: 3, queue: 5}}
	if len(got) != 1 || got[0] != want[0] {
		t.Errorf("UpdateHeartbeat calls = %+v, want %+v", got, want)
	}
}

func TestCleanupStatsUsesRetention(t *testing.T) {
	t.Setenv(config.ENGINE_STATS_RETENTION_DAYS, "7")
	repo := &fakeStatsRepo{}
	wm := NewWorkflowManager(nil, nil, nil, repo, nil, nil, nil)

	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	if err := wm.cleanupStats(now); err != nil {
		t.Fatalf("cleanupStats: %v", err)
	}
	if len(repo.cutoffs) != 1 || !repo.cutoffs[0].Equal(now.Add(-168*time.Hour)) {
		t.Errorf("DeleteOlderThan cutoffs = %v, want [%v]", repo.cutoffs, now.Add(-168*time.Hour))
	}
}

func TestBackgroundLoopsStopOnCancel(t *testing.T) {
	withQueue(t, 10, 0)
	execRepo, heartbeats := recordingExecutorRepo()
	statsRepo := &fakeStatsRepo{}
	wm := NewWorkflowManager(nil, nil, execRepo, statsRepo, nil, nil, nil)
	wm.executorID = 1

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := wm.startBackgroundLoops(ctx, 10*time.Millisecond, 20*time.Millisecond, time.Hour)

	// Wait until both loops have done real work.
	deadline := time.Now().Add(5 * time.Second)
	for len(heartbeats()) == 0 || statsRepo.calls() == 0 {
		if time.Now().After(deadline) {
			t.Fatalf("loops did not run: heartbeats=%d saves=%d", len(heartbeats()), statsRepo.calls())
		}
		time.Sleep(5 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("background loops did not exit after cancel")
	}

	hbAfter, savesAfter := len(heartbeats()), statsRepo.calls()
	time.Sleep(150 * time.Millisecond)
	if n := len(heartbeats()); n != hbAfter {
		t.Errorf("%d heartbeats arrived after cancel", n-hbAfter)
	}
	if n := statsRepo.calls(); n != savesAfter {
		t.Errorf("%d stats saves arrived after cancel", n-savesAfter)
	}
}
