package models

import "time"

// ChildWorkflowRequest represents a request to spawn a child workflow
type ChildWorkflowRequest struct {
	WorkflowType   string            // Type of child workflow to spawn
	BusinessKey    string            // Business key for the child workflow
	ExternalId     string            // External Id for the child workflow
	InitialState   string            // Not supported yet and ignored (a warning is logged): the child starts at its type's initial state
	StateVariables map[string]string // Initial state variables for the child workflow
}

// NextState is what a workflow state method returns: the state to move to, and
// optionally when to run it, any child workflows to spawn, and whether to wake
// the parent workflow.
//
// With neither NextExecution nor NextExecutionOffset set, the next state runs
// straight away in the same run. To wait, return the current state with a
// delay:
//
//	if w.StateVariables["approved"] == "" {
//		return &models.NextState{Name: "AwaitApproval", NextExecutionOffset: "1 day"}, nil
//	}
//
// The current state must then list itself in StateTransitions.
type NextState struct {
	// Name is the state to move to. It must be listed for the current state in
	// StateTransitions; any other name puts the workflow in ERROR. Naming a
	// state of type End, Manual or Error finishes the workflow.
	Name string

	// ActionLog, when not empty, is written to the workflow's action history
	// as a LOG entry. Use it for a short note an operator would want to see.
	ActionLog string

	// NextExecution runs the next state at this time. A time in the past runs
	// it at the next poll. It takes precedence over NextExecutionOffset.
	NextExecution time.Time

	// NextExecutionOffset runs the next state after this delay, such as
	// "30 seconds", "10 minutes", "2 hours", "1 day" or "1 hour 30 minutes".
	// Units are weeks, days, hours, minutes, seconds and ms, with their usual
	// short forms (w, d, h, m, s); a bare number means minutes. An offset that
	// cannot be read puts the workflow in ERROR.
	NextExecutionOffset string

	// WakeParent makes the parent workflow due at once. A child that ends
	// (FINISHED, FAILED or ERROR) wakes its parent anyway, so this is only
	// needed to wake the parent from a child that keeps running.
	WakeParent bool

	// ChildWorkflows are created when this state completes, in this
	// workflow's executor group and with its priority. See
	// gopherflow.CreateChildWorkflowRequest and BaseWorkflow.WaitForChildren.
	ChildWorkflows []ChildWorkflowRequest
}
