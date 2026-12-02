package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

const maintenanceName = "gopherflowMaintenance"

func adminRequest(path, name string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req = req.WithContext(context.WithValue(req.Context(), core.CtxKeyUserRole, domain.RoleAdmin))
	if name != "" {
		req.SetPathValue("name", name)
	}
	return req
}

func hasCreateLink(body, name string) bool {
	return strings.Contains(body, `href="/definitions/`+name+`/create"`)
}

func TestDefinitionsListHidesCreateForBuiltInMaintenance(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	tw.seedDefinition(t, maintenanceName)
	tw.Ctrl.manager.MarkBuiltIn(maintenanceName)

	w := httptest.NewRecorder()
	tw.Ctrl.definitionsHandler(w, adminRequest("/definitions", ""))
	body := w.Body.String()
	if !hasCreateLink(body, "DemoWorkflow") {
		t.Error("normal type lost its create link")
	}
	if hasCreateLink(body, maintenanceName) {
		t.Error("maintenance row must not have a create link")
	}
}

func TestDefinitionsListKeepsCreateForCallerMaintenance(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, maintenanceName)

	w := httptest.NewRecorder()
	tw.Ctrl.definitionsHandler(w, adminRequest("/definitions", ""))
	if !hasCreateLink(w.Body.String(), maintenanceName) {
		t.Error("caller-registered maintenance type must stay creatable")
	}
}

func TestDefinitionPageCreateButton(t *testing.T) {
	for _, tc := range []struct {
		name    string
		builtIn bool
		want    bool
	}{
		{"DemoWorkflow", false, true},
		{maintenanceName, true, false},
		{maintenanceName, false, true},
	} {
		tw := newTestWeb(t)
		tw.seedDefinition(t, tc.name)
		if tc.builtIn {
			tw.Ctrl.manager.MarkBuiltIn(tc.name)
		}
		w := httptest.NewRecorder()
		tw.Ctrl.definitionByNameHandler(w, adminRequest("/definitions/"+tc.name, tc.name))
		body := w.Body.String()
		if got := hasCreateLink(body, tc.name) && strings.Contains(body, "Create Workflow"); got != tc.want {
			t.Errorf("%s builtIn=%v: create button = %v, want %v", tc.name, tc.builtIn, got, tc.want)
		}
	}
}

func TestCreatePageRefusesBuiltInMaintenance(t *testing.T) {
	tw := newTestWeb(t)
	tw.Ctrl.manager.MarkBuiltIn(maintenanceName)
	w := httptest.NewRecorder()
	tw.Ctrl.createWorkflowPageHandler(w, adminRequest("/definitions/"+maintenanceName+"/create", maintenanceName))
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if !strings.Contains(w.Body.String(), "gopherflowMaintenance is managed by GopherFlow and cannot be created manually") {
		t.Errorf("unexpected body: %s", w.Body.String())
	}
}

func TestCreatePageAllowsCallerMaintenance(t *testing.T) {
	tw := newTestWeb(t)
	w := httptest.NewRecorder()
	tw.Ctrl.createWorkflowPageHandler(w, adminRequest("/definitions/"+maintenanceName+"/create", maintenanceName))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
}
