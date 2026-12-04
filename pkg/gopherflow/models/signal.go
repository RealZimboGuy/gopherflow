package models

// SignalRequest sends a signal to a workflow. At the start of the workflow's next run the engine merges
// Payload into its state variables (a later signal wins over an earlier one), sets the state variable
// lastSignal to Name and, when State is not empty, moves the workflow to State. A workflow that is not
// running is woken at once; one that is running picks the signal up as soon as the run ends.
//
// A signal is the way to hand a workflow data from outside. The state that waits for it checks a state
// variable and returns itself with a long offset until the variable is set, so it never depends on the
// signal arriving at a particular moment. A signal to a FINISHED or FAILED workflow reopens it: with State
// set it moves there, so a workflow can handle an event that comes after it ended (a refund, a correction)
// without any reopen code of its own.
type SignalRequest struct {
	Name    string            `json:"name"`
	Payload map[string]string `json:"payload,omitempty"`
	State   string            `json:"state,omitempty"`
}

// SignalResponse is the answer to an accepted signal.
type SignalResponse struct {
	SignalID int64 `json:"signalId"`
}
