package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// blockingWorkflow's Step1 waits until release is closed, then moves to End.
type blockingWorkflow struct {
	MockWorkflow
	started chan struct{}
	release chan struct{}
}

func (b *blockingWorkflow) Step1(ctx context.Context) (models.NextState, error) {
	close(b.started)
	<-b.release
	return models.NextState{Name: string(models.StateEnd)}, nil
}

func newBlocking(id int64) *blockingWorkflow {
	return &blockingWorkflow{
		MockWorkflow: MockWorkflow{WorkflowData: domain.Workflow{ID: id, State: "Step1"}},
		started:      make(chan struct{}),
		release:      make(chan struct{}),
	}
}

type shutdownRepo struct {
	MockWorkflowRepo
	mu       sync.Mutex
	states   map[int64]string
	held     []domain.Workflow
	released []int64
}

func (r *shutdownRepo) UpdateState(id int64, state string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states[id] = state
	return nil
}

// ClearExecutorId is how a finished run gives up its claim: the row is no longer held.
func (r *shutdownRepo) ClearExecutorId(id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.held[:0]
	for _, w := range r.held {
		if w.ID != id {
			kept = append(kept, w)
		}
	}
	r.held = kept
	return nil
}
func (r *shutdownRepo) FindHeldByExecutor(int64, time.Time, int) (*[]domain.Workflow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := append([]domain.Workflow(nil), r.held...)
	return &h, nil
}
func (r *shutdownRepo) ReleaseHeldWorkflow(id int64, _ int64, _ time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.released = append(r.released, id)
	return true
}
func (r *shutdownRepo) snapshot() (map[int64]string, []int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := map[int64]string{}
	for k, v := range r.states {
		s[k] = v
	}
	return s, append([]int64(nil), r.released...)
}

func newShutdownManager(repo *shutdownRepo) *WorkflowManager {
	registry := map[string]func() core.Workflow{}
	wm := NewWorkflowManager(repo, &MockWorkflowActionRepo{}, nil, nil, nil, &registry, nil)
	wm.queue = make(chan core.Workflow, 10)
	wm.executorID = 1
	return wm
}

func waitStarted(t *testing.T, b *blockingWorkflow) {
	t.Helper()
	select {
	case <-b.started:
	case <-time.After(2 * time.Second):
		t.Fatal("the workflow never started")
	}
}

func TestShutdownLetsRunningStateFinish(t *testing.T) {
	t.Setenv(config.ENGINE_SHUTDOWN_TIMEOUT, "5s")
	repo := &shutdownRepo{states: map[int64]string{}}
	wm := newShutdownManager(repo)
	ctx, cancel := context.WithCancel(context.Background())
	wm.startWorkers(ctx, 1)

	b := newBlocking(1)
	wm.hold(1)
	wm.queue <- b
	waitStarted(t, b)

	cancel()
	go wm.drain()
	time.Sleep(100 * time.Millisecond)
	close(b.release)

	select {
	case <-wm.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done() did not close after the running state finished")
	}
	if states, _ := repo.snapshot(); states[1] != string(models.StateEnd) {
		t.Errorf("state of workflow 1 = %q, want %q (the running state's result was not saved)", states[1], models.StateEnd)
	}
}

func TestShutdownReleasesQueued(t *testing.T) {
	t.Setenv(config.ENGINE_SHUTDOWN_TIMEOUT, "5s")
	repo := &shutdownRepo{states: map[int64]string{}}
	repo.held = []domain.Workflow{{ID: 1}, {ID: 2}, {ID: 3}}
	wm := newShutdownManager(repo)
	ctx, cancel := context.WithCancel(context.Background())
	wm.startWorkers(ctx, 1)

	b := newBlocking(1)
	for _, w := range []core.Workflow{b, newBlocking(2), newBlocking(3)} {
		wm.hold(w.GetWorkflowData().ID)
		wm.queue <- w
	}
	waitStarted(t, b)

	cancel()
	go wm.drain()
	time.Sleep(100 * time.Millisecond)
	close(b.release)
	<-wm.Done()

	_, released := repo.snapshot()
	if len(released) != 2 || !containsID(released, 2) || !containsID(released, 3) {
		t.Errorf("released = %v, want [2 3]", released)
	}
}

func TestShutdownTimeout(t *testing.T) {
	t.Setenv(config.ENGINE_SHUTDOWN_TIMEOUT, "300ms")
	repo := &shutdownRepo{states: map[int64]string{}}
	repo.held = []domain.Workflow{{ID: 1}}
	wm := newShutdownManager(repo)
	ctx, cancel := context.WithCancel(context.Background())
	wm.startWorkers(ctx, 1)

	b := newBlocking(1)
	defer close(b.release)
	wm.hold(1)
	wm.queue <- b
	waitStarted(t, b)

	cancel()
	start := time.Now()
	go wm.drain()
	select {
	case <-wm.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("Done() did not close after the shutdown timeout")
	}
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Errorf("drain returned after %v, before the timeout", d)
	}
	if _, released := repo.snapshot(); containsID(released, 1) {
		t.Error("a workflow still running was released")
	}
}

func containsID(ids []int64, id int64) bool {
	for _, v := range ids {
		if v == id {
			return true
		}
	}
	return false
}
