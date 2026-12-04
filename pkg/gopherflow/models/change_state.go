package models

import "time"

// ChangeStateRequest moves a workflow to State and makes it due at NextActivation (now when nil). FromStates,
// when set, requires the workflow to be in one of those states, which makes the change safe against a
// concurrent transition. StateVars are merged into the workflow's state variables in the same change.
//
// It is meant for operators repairing a workflow, and it is refused while the workflow is running. To hand a
// workflow data or move it on in normal operation, use a signal (SignalRequest), which waits for a running
// workflow instead of failing.
type ChangeStateRequest struct {
	State          string
	NextActivation *time.Time
	FromStates     []string
	StateVars      map[string]string
}
