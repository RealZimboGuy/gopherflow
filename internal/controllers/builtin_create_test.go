package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

const builtInMsg = "gopherflowMaintenance is managed by GopherFlow and cannot be created manually"

func maintenanceCreateRequest() models.CreateWorkflowRequest {
	r := validCreateRequest("ext-maint")
	r.WorkflowType = "gopherflowMaintenance"
	return r
}

func countRows(t *testing.T, rc *realController, externalID string) int {
	t.Helper()
	var n int
	if err := rc.DB.QueryRow(`SELECT COUNT(*) FROM workflow WHERE external_id = ?`, externalID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateRefusesBuiltInMaintenance(t *testing.T) {
	rc := newRealController(t)
	rc.Ctrl.WorkflowManager.MarkBuiltIn("gopherflowMaintenance")

	w := httptest.NewRecorder()
	rc.Ctrl.handleCreateWorkflow(w, postJSON(t, "/api/workflows", maintenanceCreateRequest()))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), builtInMsg) {
		t.Errorf("create: status %d body %q", w.Code, w.Body.String())
	}

	w = httptest.NewRecorder()
	rc.Ctrl.handleCreateAndWaitWorkflow(w, postJSON(t, "/api/createAndWait",
		models.CreateAndWaitRequest{CreateWorkflowRequest: maintenanceCreateRequest(), CheckSeconds: 1, WaitSeconds: 1}))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), builtInMsg) {
		t.Errorf("createAndWait: status %d body %q", w.Code, w.Body.String())
	}
	if n := countRows(t, rc, "ext-maint"); n != 0 {
		t.Errorf("%d rows inserted, want 0", n)
	}
}

func TestCreateAllowsCallerRegisteredMaintenance(t *testing.T) {
	rc := newRealController(t)
	(*rc.Ctrl.WorkflowManager.WorkflowRegistry)["gopherflowMaintenance"] = func() core.Workflow { return &testWorkflow{} }
	w := httptest.NewRecorder()
	rc.Ctrl.handleCreateWorkflow(w, postJSON(t, "/api/workflows", maintenanceCreateRequest()))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %q", w.Code, w.Body.String())
	}
}
