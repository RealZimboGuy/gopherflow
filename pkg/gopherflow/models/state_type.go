package models

// StateType classifies a workflow state. The engine uses it to decide which
// states start a workflow and which terminate it; the console uses it to colour
// the generated flow chart.
//
// Reaching a state of type End, Manual or Error ends the workflow with status
// FINISHED, and the state needs no method. The type only labels why it ended.
// A workflow's FAILED and ERROR statuses come from errors and panics, not from
// these types.
type StateType string

const (
	StateStart  StateType = "Start"  // The state a new workflow starts in.
	StateNormal StateType = "Normal" // A state with a method that does work.
	StateManual StateType = "Manual" // Ends the workflow: it needs a person, who can move it on with ChangeState.
	StateError  StateType = "Error"  // Ends the workflow: a failure the workflow handled itself.
	StateEnd    StateType = "End"    // Ends the workflow: it succeeded.
)
