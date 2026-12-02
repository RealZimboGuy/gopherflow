package engine

import (
	"context"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

func TestReleaseOrphansLeavesInFlightWorkflowsAlone(t *testing.T) {
	var asked struct {
		executor int64
		cutoff   time.Time
	}
	var released []int64
	var actions []string
	start := time.Now()
	repo := &MockWorkflowRepo{
		FindHeldByExecutorFunc: func(executorID int64, cutoff time.Time, limit int) (*[]domain.Workflow, error) {
			asked.executor, asked.cutoff = executorID, cutoff
			return &[]domain.Workflow{{ID: 1, Status: "EXECUTING"}, {ID: 2, Status: "EXECUTING"}, {ID: 3, Status: "SCHEDULED"}}, nil
		},
		ReleaseHeldWorkflowFunc: func(id int64, executorID int64, modified time.Time) bool {
			released = append(released, id)
			return id != 3 // 3 changed under us: the guarded update matched nothing
		},
	}
	actionRepo := &MockWorkflowActionRepo{SaveFunc: func(a *domain.WorkflowAction) (int64, error) {
		actions = append(actions, a.Type)
		return 1, nil
	}}
	registry := map[string]func() core.Workflow{}
	wm := NewWorkflowManager(repo, actionRepo, nil, nil, nil, &registry, nil)
	wm.executorID = 7
	wm.hold(1) // really running

	n := wm.releaseOrphans(context.Background(), 5*time.Minute)

	if asked.executor != 7 {
		t.Errorf("looked for workflows of executor %d, want 7", asked.executor)
	}
	if age := start.Sub(asked.cutoff); age < 5*time.Minute-time.Second || age > 5*time.Minute {
		t.Errorf("cutoff is %s before now, want 5m", age)
	}
	if len(released) != 2 || released[0] != 2 || released[1] != 3 {
		t.Errorf("tried to release %v, want [2 3]: workflow 1 is in flight", released)
	}
	if n != 1 {
		t.Errorf("released %d, want 1", n)
	}
	if len(actions) != 1 || actions[0] != "REPAIRED" {
		t.Errorf("actions = %v, want one REPAIRED", actions)
	}
}

func TestPollTracksWhatItClaims(t *testing.T) {
	workflowQueue = make(chan core.Workflow, 10)
	defer func() { close(workflowQueue) }()

	var wm *WorkflowManager
	heldDuringClaim := map[int64]bool{}
	repo := &MockWorkflowRepo{
		FindPendingWorkflowsFunc: func(size int, executorGroup string) (*[]domain.Workflow, error) {
			return &[]domain.Workflow{{ID: 1, WorkflowType: "MockWorkflow"}, {ID: 2, WorkflowType: "MockWorkflow"}}, nil
		},
		MarkWorkflowAsScheduledForExecutionFunc: func(id int64, executorId int64, modified time.Time) bool {
			heldDuringClaim[id] = wm.holding(id)
			return id == 1 // the claim on 2 is lost to another node
		},
	}
	registry := map[string]func() core.Workflow{"MockWorkflow": func() core.Workflow { return &MockWorkflow{} }}
	wm = NewWorkflowManager(repo, &MockWorkflowActionRepo{}, nil, nil, nil, &registry, nil)

	wm.pollAndRunWorkflows(context.Background())

	if !heldDuringClaim[1] || !heldDuringClaim[2] {
		t.Errorf("held while claiming = %v, want both recorded before the claim is written", heldDuringClaim)
	}
	if !wm.holding(1) {
		t.Error("a claimed workflow is not tracked as in flight")
	}
	if wm.holding(2) {
		t.Error("a workflow whose claim failed is still tracked as in flight")
	}
}

func TestWorkerReportsEachFinishedRun(t *testing.T) {
	queue := make(chan core.Workflow, 1)
	done := make(chan int64, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Worker(ctx, 0, 1, &MockWorkflowRepo{}, &MockWorkflowActionRepo{}, queue, nil, func(id int64) { done <- id })

	queue <- &MockWorkflow{WorkflowData: domain.Workflow{ID: 42, State: "Step1"}, ShouldPanic: true}

	select {
	case id := <-done:
		if id != 42 {
			t.Errorf("reported workflow %d, want 42", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the worker did not report the finished run")
	}
}

// Losing a claim to another node is normal with several nodes and must not write to the workflow's history.
func TestPollWritesNoActionForALostClaim(t *testing.T) {
	workflowQueue = make(chan core.Workflow, 10)
	defer func() { close(workflowQueue) }()

	var actions []string
	repo := &MockWorkflowRepo{
		FindPendingWorkflowsFunc: func(size int, executorGroup string) (*[]domain.Workflow, error) {
			return &[]domain.Workflow{{ID: 1, WorkflowType: "MockWorkflow"}}, nil
		},
		MarkWorkflowAsScheduledForExecutionFunc: func(id int64, executorId int64, modified time.Time) bool { return false },
	}
	actionRepo := &MockWorkflowActionRepo{SaveFunc: func(a *domain.WorkflowAction) (int64, error) {
		actions = append(actions, a.Type)
		return 1, nil
	}}
	registry := map[string]func() core.Workflow{"MockWorkflow": func() core.Workflow { return &MockWorkflow{} }}
	wm := NewWorkflowManager(repo, actionRepo, nil, nil, nil, &registry, nil)

	wm.pollAndRunWorkflows(context.Background())

	if len(actions) != 0 {
		t.Errorf("a lost claim wrote actions %v, want none", actions)
	}
}
