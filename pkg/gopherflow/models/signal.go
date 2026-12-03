package models

// SignalRequest sends a signal to a workflow. At the start of the workflow's next run the engine merges
// Payload into its state variables (a later signal wins over an earlier one), sets the state variable
// lastSignal to Name and, when State is not empty, moves the workflow to State. A workflow that is not
// running is woken at once; one that is running picks the signal up as soon as the run ends.
type SignalRequest struct {
	Name    string            `json:"name"`
	Payload map[string]string `json:"payload,omitempty"`
	State   string            `json:"state,omitempty"`
}

// SignalResponse is the answer to an accepted signal.
type SignalResponse struct {
	SignalID int64 `json:"signalId"`
}
