package controllers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// roleMux wires every API controller onto a fresh mux against one real database, with an ADMIN and a READ_ONLY
// user that each have an API key and a session cookie.
type roleMux struct {
	mux *http.ServeMux
	rc  *realController
}

const (
	adminKey    = "key-admin-role"
	readOnlyKey = "key-readonly-role"
)

func newRoleMux(t *testing.T) *roleMux {
	t.Helper()
	rc := newRealController(t)
	exp := time.Now().Add(time.Hour).UTC()
	for _, u := range []struct{ name, key, role, session string }{
		{"boss", adminKey, domain.RoleAdmin, "sess-admin"},
		{"viewer", readOnlyKey, domain.RoleReadOnly, "sess-ro"},
	} {
		id, err := rc.Users.Save(&domain.User{Username: u.name, Password: "x", Role: u.role,
			ApiKey: sql.NullString{String: u.key, Valid: true}, Enabled: sql.NullBool{Bool: true, Valid: true}})
		if err != nil {
			t.Fatalf("seed %s: %v", u.name, err)
		}
		if err := rc.Users.UpdateSession(id, u.session, exp); err != nil {
			t.Fatalf("session %s: %v", u.name, err)
		}
	}
	if err := rc.Defs.Save(&domain.WorkflowDefinition{Name: "DemoWorkflow", Description: "d", Created: time.Now(), Updated: time.Now(), FlowChart: "flowchart TD"}); err != nil {
		t.Fatalf("seed definition: %v", err)
	}
	mux := http.NewServeMux()
	rc.Ctrl.Routes(mux)
	NewActionsController(rc.Workflow, rc.Actions, rc.Users).Routes(mux)
	NewExecutorsController(repository.NewExecutorRepository(rc.DB, core.NewRealClock()), rc.Users).Routes(mux)
	NewUsersController(rc.Users).Routes(mux)
	return &roleMux{mux: mux, rc: rc}
}

func (m *roleMux) do(method, path, body, credential string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	switch {
	case strings.HasPrefix(credential, "key-"):
		req.Header.Set("X-API-Key", credential)
	case strings.HasPrefix(credential, "sess-"):
		req.AddCookie(&http.Cookie{Name: "sessionId", Value: credential})
	}
	w := httptest.NewRecorder()
	m.mux.ServeHTTP(w, req)
	return w
}

type routeCase struct {
	method, path, body string
	adminOnly          bool
}

// Every API route registered in internal/controllers, with the request shape that reaches its handler.
func apiRoutes(id string) []routeCase {
	return []routeCase{
		{"POST", "/api/workflows", `{}`, true},
		{"PUT", "/api/workflows", `{}`, true}, // registered without a method: the guard must not depend on it
		{"POST", "/api/createAndWait", `{}`, true},
		{"GET", "/api/createAndWait", ``, true},
		{"POST", "/api/workflows/" + id + "/state", `{}`, true},
		{"POST", "/api/workflows/" + id + "/stateAndWait", `{}`, true},
		{"POST", "/api/workflows/" + id + "/statevars", `{}`, true},
		{"POST", "/api/workflows/" + id + "/restore", `{}`, true},
		{"GET", "/api/users", ``, true},
		{"POST", "/api/users", `{"username":"zz","password":"pw"}`, true},
		{"GET", "/api/users/1", ``, true},
		{"DELETE", "/api/users/99999", ``, true},
		{"GET", "/api/workflows/" + id, ``, false},
		{"GET", "/api/workflowByExternalId/ext-1", ``, false},
		{"POST", "/api/workflows/search", `{}`, false},
		{"GET", "/api/definitions", ``, false},
		{"GET", "/api/definitions/DemoWorkflow", ``, false},
		{"GET", "/api/actions/byWorkflowId/" + id, ``, false},
		{"GET", "/api/executors", ``, false},
	}
}

func TestReadOnlyAPIKeyIsForbiddenOnAdminRoutesAndAllowedOnReads(t *testing.T) {
	m := newRoleMux(t)
	id := itoa(m.rc.seedWorkflow(t, "ext-1"))

	for _, cred := range []string{readOnlyKey, "sess-ro"} {
		for _, rt := range apiRoutes(id) {
			w := m.do(rt.method, rt.path, rt.body, cred)
			if rt.adminOnly {
				if w.Code != http.StatusForbidden || strings.TrimSpace(w.Body.String()) != "Forbidden: read-only user" {
					t.Errorf("%s %s %s: status %d body %q, want 403 Forbidden: read-only user", cred, rt.method, rt.path, w.Code, w.Body.String())
				}
				continue
			}
			if w.Code != http.StatusOK {
				t.Errorf("%s %s %s: status %d, want 200; body %s", cred, rt.method, rt.path, w.Code, w.Body.String())
			}
		}
	}
}

func TestAdminIsNeverForbiddenOnAPIRoutes(t *testing.T) {
	m := newRoleMux(t)
	id := itoa(m.rc.seedWorkflow(t, "ext-1"))
	for _, cred := range []string{adminKey, "sess-admin"} {
		for _, rt := range apiRoutes(id) {
			if w := m.do(rt.method, rt.path, rt.body, cred); w.Code == http.StatusForbidden || w.Code == http.StatusUnauthorized {
				t.Errorf("%s %s %s: status %d, want admin to get through", cred, rt.method, rt.path, w.Code)
			}
		}
	}
}

func TestReadOnlyCannotChangeAnythingEvenWithValidPayloads(t *testing.T) {
	m := newRoleMux(t)
	rc := m.rc
	id := rc.seedWorkflow(t, "ext-1")
	before, _ := rc.Workflow.FindByID(id)

	m.do("POST", "/api/workflows/"+itoa(id)+"/state", `{"state":"Review"}`, readOnlyKey)
	m.do("POST", "/api/workflows/"+itoa(id)+"/statevars", `{"key":"k","value":"v"}`, readOnlyKey)
	if w := m.do("POST", "/api/workflows", `{"workflowType":"DemoWorkflow","businessKey":"b","externalId":"new-ro","stateVars":{}}`, readOnlyKey); w.Code != 403 {
		t.Errorf("create status %d", w.Code)
	}
	if got, _ := rc.Workflow.FindByExternalId("new-ro"); got != nil {
		t.Error("read-only create persisted a workflow")
	}
	after, _ := rc.Workflow.FindByID(id)
	if after.State != before.State {
		t.Errorf("state changed from %q to %q", before.State, after.State)
	}
	if u, _ := rc.Users.FindByUsername("zz"); u != nil {
		t.Error("user created by read-only")
	}
}

func TestDemotionTakesEffectImmediately(t *testing.T) {
	m := newRoleMux(t)
	if w := m.do("GET", "/api/users", ``, adminKey); w.Code != http.StatusOK {
		t.Fatalf("admin status %d", w.Code)
	}
	u, _ := m.rc.Users.FindByApiKey(adminKey)
	if err := m.rc.Users.UpdateUser(u.ID, u.Username, u.ApiKey, u.Enabled, domain.RoleReadOnly); err != nil {
		t.Fatal(err)
	}
	for _, cred := range []string{adminKey, "sess-admin"} {
		if w := m.do("GET", "/api/users", ``, cred); w.Code != http.StatusForbidden {
			t.Errorf("%s after demotion: status %d, want 403", cred, w.Code)
		}
	}
}

func TestAdminRoutesStillRequireAuthentication(t *testing.T) {
	m := newRoleMux(t)
	for _, rt := range apiRoutes("1") {
		if !rt.adminOnly {
			continue
		}
		w := m.do(rt.method, rt.path, rt.body, "")
		if w.Code != http.StatusSeeOther && w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s unauthenticated: status %d, want redirect or 401", rt.method, rt.path, w.Code)
		}
	}
	if w := m.do("GET", "/api/users", ``, "key-nonsense"); w.Code != http.StatusUnauthorized {
		t.Errorf("bad key status %d", w.Code)
	}
}

func TestCreateUserRoleViaAPI(t *testing.T) {
	m := newRoleMux(t)
	cases := []struct {
		name, body string
		status     int
		role       string
	}{
		{"omitted defaults to admin", `{"username":"u-omit","password":"pw"}`, http.StatusCreated, domain.RoleAdmin},
		{"read only", `{"username":"u-ro","password":"pw","role":"READ_ONLY"}`, http.StatusCreated, domain.RoleReadOnly},
		{"explicit admin", `{"username":"u-adm","password":"pw","role":"ADMIN"}`, http.StatusCreated, domain.RoleAdmin},
		{"unknown role", `{"username":"u-root","password":"pw","role":"ROOT"}`, http.StatusBadRequest, ""},
		{"lowercase role", `{"username":"u-low","password":"pw","role":"admin"}`, http.StatusBadRequest, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := m.do("POST", "/api/users", c.body, adminKey)
			if w.Code != c.status {
				t.Fatalf("status %d, want %d; body %s", w.Code, c.status, w.Body.String())
			}
			var name struct{ Username string }
			_ = json.Unmarshal([]byte(c.body), &name)
			stored, _ := m.rc.Users.FindByUsername(name.Username)
			if c.status == http.StatusBadRequest {
				if stored != nil {
					t.Error("user persisted despite 400")
				}
				return
			}
			if stored == nil || stored.Role != c.role {
				t.Errorf("stored %+v, want role %s", stored, c.role)
			}
			var resp domain.User
			_ = json.Unmarshal(w.Body.Bytes(), &resp)
			if resp.Role != c.role {
				t.Errorf("response role %q, want %q", resp.Role, c.role)
			}
		})
	}
}

func TestUsersListIncludesRole(t *testing.T) {
	m := newRoleMux(t)
	w := m.do("GET", "/api/users", ``, adminKey)
	if !strings.Contains(w.Body.String(), `"role":"READ_ONLY"`) || !strings.Contains(w.Body.String(), `"role":"ADMIN"`) {
		t.Errorf("body lacks roles: %s", w.Body.String())
	}
}

func TestDeleteLastEnabledAdminIsRefused(t *testing.T) {
	m := newRoleMux(t)
	rc := m.rc
	// seeded admin (id 1) and "boss" are both enabled admins; disable the seeded one so boss is the last.
	seeded, _ := rc.Users.FindById(1)
	if err := rc.Users.UpdateUser(1, seeded.Username, seeded.ApiKey, sql.NullBool{Bool: false, Valid: true}, domain.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	boss, _ := rc.Users.FindByApiKey(adminKey)

	w := m.do("DELETE", "/api/users/"+itoa(boss.ID), ``, adminKey)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "cannot remove the last enabled admin") {
		t.Errorf("status %d body %s, want 409 with the last-admin message", w.Code, w.Body.String())
	}
	if got, _ := rc.Users.FindById(boss.ID); got == nil {
		t.Error("last admin was deleted")
	}

	// a read-only user and a disabled admin can still be deleted
	viewer, _ := rc.Users.FindByApiKey(readOnlyKey)
	if w := m.do("DELETE", "/api/users/"+itoa(viewer.ID), ``, adminKey); w.Code != http.StatusNoContent {
		t.Errorf("deleting read-only: status %d", w.Code)
	}
	if w := m.do("DELETE", "/api/users/1", ``, adminKey); w.Code != http.StatusNoContent {
		t.Errorf("deleting disabled admin: status %d", w.Code)
	}
}

func TestRequireAdminOnTheAuthController(t *testing.T) {
	repo := &MockUserRepo{
		FindByApiKeyFunc: func(k string) (*domain.User, error) {
			switch k {
			case "ro":
				return &domain.User{Username: "ro", Role: domain.RoleReadOnly, Enabled: sql.NullBool{Bool: true, Valid: true}}, nil
			case "legacy": // a row with no role reads as admin
				return &domain.User{Username: "legacy", Enabled: sql.NullBool{Bool: true, Valid: true}}, nil
			}
			return nil, nil
		},
	}
	ac := NewBaseController(repo)
	var gotRole any
	h := ac.RequireAdmin(func(w http.ResponseWriter, r *http.Request) {
		gotRole = r.Context().Value(core.CtxKeyUserRole)
	})
	for key, want := range map[string]int{"ro": 403, "legacy": 200, "unknown": 401} {
		req := httptest.NewRequest("GET", "/x", nil)
		req.Header.Set("X-API-Key", key)
		w := httptest.NewRecorder()
		h(w, req)
		if w.Code != want {
			t.Errorf("key %s: status %d, want %d", key, w.Code, want)
		}
	}
	if gotRole != domain.RoleAdmin {
		t.Errorf("role in context = %v, want ADMIN", gotRole)
	}
	// the /login bypass in RequireAuth must not turn into an admin bypass
	req := httptest.NewRequest("GET", "/login", nil)
	w := httptest.NewRecorder()
	h(w, req)
	if w.Code != http.StatusForbidden {
		t.Errorf("/login through RequireAdmin: status %d, want 403", w.Code)
	}
}
