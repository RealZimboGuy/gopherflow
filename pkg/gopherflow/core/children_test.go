package core

import (
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

func parentWith(statuses ...string) *BaseWorkflow {
	b := &BaseWorkflow{WorkflowState: &domain.Workflow{ID: 1, State: "Wait"}}
	for i, s := range statuses {
		b.ChildWorkflows = append(b.ChildWorkflows, domain.Workflow{ID: int64(10 + i), Status: s})
	}
	return b
}

func TestChildrenStatusCounts(t *testing.T) {
	got := parentWith("FINISHED", "FAILED", "ERROR", "IN_PROGRESS", "NEW", "FINISHED").ChildrenStatus()
	if got.Total != 6 || got.Finished != 2 || got.Failed != 2 || got.Active != 2 {
		t.Errorf("ChildrenStatus = %+v, want total 6, finished 2, failed 2, active 2", got)
	}
	if len(got.FailedIDs) != 2 || got.FailedIDs[0] != 11 || got.FailedIDs[1] != 12 {
		t.Errorf("FailedIDs = %v, want [11 12]", got.FailedIDs)
	}
}

func TestWaitForChildrenStaysWhileActive(t *testing.T) {
	ns := parentWith("FINISHED", "IN_PROGRESS").WaitForChildren("Done", "Failed", "10 minutes")
	if ns.Name != "Wait" || ns.NextExecutionOffset != "10 minutes" {
		t.Errorf("NextState = %+v, want Wait with offset 10 minutes", ns)
	}
}

func TestWaitForChildrenFailedRoute(t *testing.T) {
	ns := parentWith("FINISHED", "FAILED").WaitForChildren("Done", "Failed", "10 minutes")
	if ns.Name != "Failed" || ns.NextExecutionOffset != "" {
		t.Errorf("NextState = %+v, want Failed now", ns)
	}
}

func TestWaitForChildrenNoFailedRouteGoesDone(t *testing.T) {
	ns := parentWith("FINISHED", "ERROR").WaitForChildren("Done", "", "10 minutes")
	if ns.Name != "Done" {
		t.Errorf("NextState = %+v, want Done", ns)
	}
}

func TestWaitForChildrenAllFinished(t *testing.T) {
	ns := parentWith("FINISHED", "FINISHED").WaitForChildren("Done", "Failed", "10 minutes")
	if ns.Name != "Done" {
		t.Errorf("NextState = %+v, want Done", ns)
	}
}

func TestWaitForChildrenNoChildren(t *testing.T) {
	ns := parentWith().WaitForChildren("Done", "Failed", "10 minutes")
	if ns.Name != "Done" {
		t.Errorf("NextState = %+v, want Done", ns)
	}
}
