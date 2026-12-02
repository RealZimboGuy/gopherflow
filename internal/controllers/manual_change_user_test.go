package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// Manual state changes and state var updates record who made them in the workflow's action log.
func TestManualChangesLogTheUsername(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedWorkflow(t, "ext-who")

	as := func(r *http.Request, user string) *http.Request {
		r.SetPathValue("id", itoa(id))
		if user == "" {
			return r
		}
		return r.WithContext(context.WithValue(r.Context(), core.CtxKeyUsername, user))
	}
	hasAction := func(text string) bool {
		actions, err := rc.Actions.FindAllByWorkflowID(id)
		if err != nil {
			t.Fatalf("FindAllByWorkflowID: %v", err)
		}
		for _, a := range *actions {
			if a.Type == "LOG" && a.Text == text {
				return true
			}
		}
		return false
	}
	call := func(h http.HandlerFunc, r *http.Request) {
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d; body %s", w.Code, w.Body.String())
		}
	}

	call(rc.Ctrl.handleUpdateWorkflowState, as(postJSON(t, "/api/workflows/1/state", models.UpdateWorkflowStateRequest{State: "Review"}), "alice"))
	if want := "User alice manually changed state to Review"; !hasAction(want) {
		t.Errorf("missing action %q", want)
	}

	call(rc.Ctrl.handleUpdateStateVar, as(postJSON(t, "/api/workflows/1/stateVar", models.UpdateStateVarRequest{Key: "colour", Value: "blue"}), "bob"))
	if want := "User bob updated state var: colour"; !hasAction(want) {
		t.Errorf("missing action %q", want)
	}

	call(rc.Ctrl.handleUpdateWorkflowState, as(postJSON(t, "/api/workflows/1/state", models.UpdateWorkflowStateRequest{State: "Init"}), ""))
	if want := "User unknown manually changed state to Init"; !hasAction(want) {
		t.Errorf("missing action %q", want)
	}
}
