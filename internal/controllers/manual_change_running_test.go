package controllers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// A manual state change is refused while a worker holds the workflow: the worker
// would overwrite it when it finishes.
func TestManualStateChangeIsRefusedWhileTheWorkflowRuns(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedWorkflow(t, "ext-running")

	for _, status := range []string{"SCHEDULED", "EXECUTING"} {
		if err := rc.Workflow.UpdateWorkflowStatus(id, status); err != nil {
			t.Fatalf("UpdateWorkflowStatus: %v", err)
		}
		before, err := rc.Workflow.FindByID(id)
		if err != nil {
			t.Fatalf("FindByID: %v", err)
		}

		handlers := map[string]struct {
			h    http.HandlerFunc
			body any
		}{
			"state": {rc.Ctrl.handleUpdateWorkflowState, models.UpdateWorkflowStateRequest{State: "Review"}},
			"stateAndWait": {rc.Ctrl.handleUpdateWorkflowStateAndWait, models.UpdateWorkflowStateAndWaitRequest{
				UpdateWorkflowStateRequest: models.UpdateWorkflowStateRequest{State: "Review"}, WaitSeconds: 1, CheckSeconds: 1}},
		}
		for name, tc := range handlers {
			r := postJSON(t, "/api/workflows/1/"+name, tc.body)
			r.SetPathValue("id", itoa(id))
			w := httptest.NewRecorder()
			tc.h(w, r)

			if w.Code != http.StatusConflict {
				t.Errorf("%s while %s: status = %d, want 409; body %s", name, status, w.Code, w.Body.String())
			}
			after, err := rc.Workflow.FindByID(id)
			if err != nil {
				t.Fatalf("FindByID: %v", err)
			}
			if after.State != before.State || after.Status != status {
				t.Errorf("%s while %s: workflow changed to %s/%s, want it untouched", name, status, after.Status, after.State)
			}
		}
	}
}
