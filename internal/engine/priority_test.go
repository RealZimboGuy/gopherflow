package engine

import (
	"context"
	"testing"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

func TestLowPriorityCap(t *testing.T) {
	cases := []struct{ workers, percent, want int }{
		{4, 50, 2}, {4, 1, 1}, {4, 0, 0}, {4, 100, -1}, {15, 50, 7}, {4, -5, 0}, {4, 150, -1}, {0, 50, 0},
	}
	for _, c := range cases {
		if got := lowPriorityCap(c.workers, c.percent); got != c.want {
			t.Errorf("lowPriorityCap(%d, %d) = %d, want %d", c.workers, c.percent, got, c.want)
		}
	}
}

type claimCall struct{ priority, limit int }

// pollManager returns a manager with the given queue capacity whose claims are recorded in calls. A claim of
// priority p returns rows[p] rows of type A with that priority.
func pollManager(t *testing.T, queueCap int, rows map[int]int, calls *[]claimCall) *WorkflowManager {
	t.Helper()
	next := int64(100)
	repo := &MockWorkflowRepo{
		ClaimPendingWorkflowsFunc: func(executorID int64, group string, types []string, priority int, limit int, beforeClaim func([]int64)) (*[]domain.Workflow, error) {
			*calls = append(*calls, claimCall{priority, limit})
			out := []domain.Workflow{}
			for i := 0; i < rows[priority] && i < limit; i++ {
				next++
				out = append(out, domain.Workflow{ID: next, WorkflowType: "A", Priority: priority})
			}
			ids := make([]int64, len(out))
			for i, wf := range out {
				ids[i] = wf.ID
			}
			if beforeClaim != nil && len(ids) > 0 {
				beforeClaim(ids)
			}
			return &out, nil
		},
	}
	registry := map[string]func() core.Workflow{"A": func() core.Workflow { return &MockWorkflow{} }}
	wm := NewWorkflowManager(repo, &MockWorkflowActionRepo{}, nil, nil, nil, &registry, nil)
	wm.queue = make(chan core.Workflow, queueCap)
	return wm
}

func TestPollClaimsNormalBeforeLow(t *testing.T) {
	t.Setenv(config.ENGINE_BATCH_SIZE, "4")
	t.Setenv(config.ENGINE_EXECUTOR_SIZE, "4")
	t.Setenv(config.ENGINE_LOW_PRIORITY_MAX_PERCENT, "50")

	var calls []claimCall
	wm := pollManager(t, 4, map[int]int{models.PriorityNormal: 3, models.PriorityLow: 5}, &calls)
	wm.pollAndRunWorkflows(context.Background())
	if len(calls) != 2 || calls[0] != (claimCall{models.PriorityNormal, 4}) || calls[1] != (claimCall{models.PriorityLow, 1}) {
		t.Fatalf("claims = %v, want normal limit 4 then low limit 1", calls)
	}
	if len(wm.queue) != 4 || len(wm.lowInFlight) != 1 {
		t.Errorf("queue %d, low in flight %d; want 4 and 1", len(wm.queue), len(wm.lowInFlight))
	}

	calls = nil
	wm = pollManager(t, 4, map[int]int{models.PriorityNormal: 4, models.PriorityLow: 5}, &calls)
	wm.pollAndRunWorkflows(context.Background())
	if len(calls) != 1 || calls[0].priority != models.PriorityNormal {
		t.Errorf("claims = %v, want only the normal claim when normal work fills the queue", calls)
	}
}

func TestPollRespectsLowInFlight(t *testing.T) {
	t.Setenv(config.ENGINE_BATCH_SIZE, "8")
	t.Setenv(config.ENGINE_EXECUTOR_SIZE, "4")
	t.Setenv(config.ENGINE_LOW_PRIORITY_MAX_PERCENT, "50")

	var calls []claimCall
	wm := pollManager(t, 8, map[int]int{models.PriorityLow: 5}, &calls)
	wm.pollAndRunWorkflows(context.Background())
	if len(wm.lowInFlight) != 2 {
		t.Fatalf("low in flight after first poll = %d, want 2 (the cap)", len(wm.lowInFlight))
	}
	calls = nil
	wm.pollAndRunWorkflows(context.Background())
	for _, c := range calls {
		if c.priority == models.PriorityLow {
			t.Errorf("low claim %v made while the cap is already held", c)
		}
	}

	t.Setenv(config.ENGINE_LOW_PRIORITY_MAX_PERCENT, "0")
	calls = nil
	wm = pollManager(t, 8, map[int]int{models.PriorityNormal: 1, models.PriorityLow: 5}, &calls)
	wm.pollAndRunWorkflows(context.Background())
	if len(calls) != 1 || calls[0].priority != models.PriorityNormal || len(wm.queue) != 1 {
		t.Errorf("at 0%%: claims = %v, queue %d; want the normal claim only", calls, len(wm.queue))
	}
}

func TestLowInFlightClearedOnUnhold(t *testing.T) {
	wm := &WorkflowManager{}
	wm.hold(5)
	wm.markLow(5)
	if len(wm.lowInFlight) != 1 {
		t.Fatal("markLow did not record the id")
	}
	wm.unhold(5)
	if len(wm.lowInFlight) != 0 || wm.holding(5) {
		t.Error("unhold left the id in flight")
	}
}
