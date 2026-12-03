package models

// ChildrenStatus counts a parent's child workflows by outcome. FINISHED counts as Finished, FAILED and ERROR
// as Failed, and every other status as Active.
type ChildrenStatus struct {
	Total     int
	Active    int
	Finished  int
	Failed    int
	FailedIDs []int64 // ids of the failed children, in the order they were loaded
}

// ChildEnded reports whether a workflow status is one a child does not leave on its own: FINISHED, FAILED or
// ERROR.
func ChildEnded(status string) bool {
	return status == "FINISHED" || status == "FAILED" || status == "ERROR"
}
