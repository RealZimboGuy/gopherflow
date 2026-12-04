package core

import (
	"encoding/json"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
	"log/slog"

	domain "github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// BaseWorkflow holds common workflow state and provides shared setup logic.
type BaseWorkflow struct {
	StateVariables map[string]string
	WorkflowState  *domain.Workflow
	ChildWorkflows []domain.Workflow
}

// Setup initializes the base workflow with the given workflow instance and parses state variables from JSON, if present.
func (b *BaseWorkflow) Setup(wf *domain.Workflow) {
	b.WorkflowState = wf
	if b.StateVariables == nil {
		b.StateVariables = make(map[string]string)
	}
	// if there are state vars then try parse them to have loaded in
	if wf.StateVars.Valid && wf.StateVars.String != "" && wf.StateVars.String != "null" {
		// Reset map before loading to avoid carrying stale values when reusing instance
		b.StateVariables = make(map[string]string)
		if err := json.Unmarshal([]byte(wf.StateVars.String), &b.StateVariables); err != nil {
			slog.Error("Error parsing state vars", "error", err)
		}
	}
}

// SetChildWorkflows records the child workflows spawned by this workflow. The
// engine calls this at the start of each run so ChildrenStatus and
// WaitForChildren can report their current status.
func (b *BaseWorkflow) SetChildWorkflows(children []domain.Workflow) {
	b.ChildWorkflows = children
}

// ChildrenStatus counts this workflow's children by outcome. The children are the ones the engine loaded at the
// start of the current run.
func (b *BaseWorkflow) ChildrenStatus() models.ChildrenStatus {
	var cs models.ChildrenStatus
	for _, c := range b.ChildWorkflows {
		cs.Total++
		switch c.Status {
		case "FINISHED":
			cs.Finished++
		case "FAILED", "ERROR":
			cs.Failed++
			cs.FailedIDs = append(cs.FailedIDs, c.ID)
		default:
			cs.Active++
		}
	}
	return cs
}

// WaitForChildren is the next state for a parent waiting on its children ("fan-in"). While any child is still
// active it stays in the current state and runs again after recheck (an offset such as "10 minutes"); the
// engine also wakes it as soon as a child ends, so recheck is only a safety net. When every child has ended it
// moves to onFailed if any child failed (FAILED or ERROR) and onFailed is not empty, otherwise to onDone. A
// workflow with no children moves to onDone.
//
// The current state must list itself, onDone and onFailed in StateTransitions.
func (b *BaseWorkflow) WaitForChildren(onDone, onFailed, recheck string) *models.NextState {
	cs := b.ChildrenStatus()
	if cs.Active > 0 {
		return &models.NextState{Name: b.WorkflowState.State, NextExecutionOffset: recheck}
	}
	if cs.Failed > 0 && onFailed != "" {
		return &models.NextState{Name: onFailed}
	}
	return &models.NextState{Name: onDone}
}
