package models

import "time"

// ChangeStateRequest moves a workflow to State and makes it due at NextActivation (now when nil). FromStates,
// when set, requires the workflow to be in one of those states, which makes the change safe against a
// concurrent transition. StateVars are merged into the workflow's state variables in the same change.
type ChangeStateRequest struct {
	State          string
	NextActivation *time.Time
	FromStates     []string
	StateVars      map[string]string
}
