package controllers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

func postSignal(rc *realController, id string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/"+id+"/signal", bytes.NewBufferString(body))
	req.SetPathValue("id", id)
	ctx := context.WithValue(req.Context(), core.CtxKeyUsername, "tester")
	ctx = context.WithValue(ctx, core.CtxKeyUserRole, domain.RoleAdmin)
	rr := httptest.NewRecorder()
	rc.Ctrl.handleSignalWorkflow(rr, req.WithContext(ctx))
	return rr
}

func TestSignalAccepted(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedWorkflow(t, "sig-ok")
	rr := postSignal(rc, strconv.FormatInt(id, 10), `{"name":"approve","payload":{"approved":"yes"},"state":"Review"}`)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", rr.Code, rr.Body.String())
	}
	var resp struct {
		SignalID int64 `json:"signalId"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil || resp.SignalID == 0 {
		t.Fatalf("body = %s, want a signalId", rr.Body.String())
	}
	pending, err := rc.Workflow.PendingSignals(id)
	if err != nil || len(pending) != 1 || pending[0].Name != "approve" || pending[0].TargetState != "Review" {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
}

func TestSignalRejectsUnknownState(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedWorkflow(t, "sig-bad-state")
	rr := postSignal(rc, strconv.FormatInt(id, 10), `{"name":"x","state":"NoSuchState"}`)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rr.Code, rr.Body.String())
	}
}

func TestSignalRequiresName(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedWorkflow(t, "sig-no-name")
	if rr := postSignal(rc, strconv.FormatInt(id, 10), `{"payload":{"a":"b"}}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rr.Code)
	}
}

func TestSignalFinishedWorkflow409(t *testing.T) {
	rc := newRealController(t)
	for _, status := range []string{"FINISHED", "FAILED", "ERROR"} {
		id := rc.seedWorkflow(t, "sig-done-"+status)
		if err := rc.Workflow.UpdateWorkflowStatus(id, status); err != nil {
			t.Fatal(err)
		}
		if rr := postSignal(rc, strconv.FormatInt(id, 10), `{"name":"late"}`); rr.Code != http.StatusConflict {
			t.Errorf("%s: status = %d, want 409", status, rr.Code)
		}
	}
}

func TestSignalUnknownWorkflow404(t *testing.T) {
	rc := newRealController(t)
	if rr := postSignal(rc, "999999", `{"name":"x"}`); rr.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
}
