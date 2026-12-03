package web

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// roleWeb is a testWeb with the real route table mounted on a fresh mux plus an ADMIN and a READ_ONLY session.
type roleWeb struct {
	*testWeb
	mux *http.ServeMux
}

func newRoleWeb(t *testing.T) *roleWeb {
	t.Helper()
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	exp := time.Now().Add(time.Hour).UTC()
	for _, u := range []struct{ name, role, session string }{
		{"boss", domain.RoleAdmin, "sess-admin"},
		{"viewer", domain.RoleReadOnly, "sess-ro"},
	} {
		id, err := tw.Users.Save(&domain.User{Username: u.name, Password: "x", Role: u.role, Enabled: sql.NullBool{Bool: true, Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		if err := tw.Users.UpdateSession(id, u.session, exp); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	tw.Ctrl.Routes(mux)
	return &roleWeb{testWeb: tw, mux: mux}
}

func (rw *roleWeb) do(method, path, session string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if session != "" {
		req.AddCookie(&http.Cookie{Name: "sessionId", Value: session})
	}
	w := httptest.NewRecorder()
	rw.mux.ServeHTTP(w, req)
	return w
}

type webRoute struct {
	method, path string
	adminOnly    bool
}

func webRoutes(live, archived int64) []webRoute {
	l, a := strconv.FormatInt(live, 10), strconv.FormatInt(archived, 10)
	return []webRoute{
		// any signed-in user
		{"GET", "/", false}, {"GET", "/home/overview", false}, {"GET", "/home/inprogresscount", false},
		{"GET", "/home/nextexecutioncount", false}, {"GET", "/search", false}, {"GET", "/search/results", false},
		{"GET", "/search/states?workflowType=DemoWorkflow", false}, {"GET", "/details/" + l, false},
		{"GET", "/details/" + a, false}, {"GET", "/executors", false}, {"GET", "/executors/live", false},
		{"GET", "/definitions", false}, {"GET", "/definitions/DemoWorkflow", false},
		{"GET", "/account/password", false}, {"POST", "/account/password", false},
		// admin only
		{"GET", "/settings", true}, {"GET", "/definitions/DemoWorkflow/create", true},
		{"POST", "/details/" + a + "/restore", true}, {"POST", "/details/" + l + "/restore", true},
		{"GET", "/users", true}, {"GET", "/users/create", true}, {"POST", "/users/create", true},
		{"GET", "/users/1/edit", true}, {"POST", "/users/1/edit", true}, {"POST", "/users/1/delete", true},
		{"POST", "/users/2/delete", true},
	}
}

func TestConsoleRoutesByRole(t *testing.T) {
	rw := newRoleWeb(t)
	live := rw.seedWorkflow(t, "ext-live")
	arch := rw.seedWorkflow(t, "ext-arch")
	rw.archiveWorkflow(t, arch)

	routes := webRoutes(live, arch)
	for _, rt := range routes {
		ro := rw.do(rt.method, rt.path, "sess-ro", url.Values{})
		if rt.adminOnly {
			if ro.Code != http.StatusForbidden {
				t.Errorf("read-only %s %s: status %d, want 403 (no redirect)", rt.method, rt.path, ro.Code)
			}
			if !strings.Contains(ro.Body.String(), "Forbidden: read-only user") {
				t.Errorf("read-only %s %s: body lacks the message: %s", rt.method, rt.path, ro.Body.String())
			}
		} else if ro.Code != http.StatusOK {
			t.Errorf("read-only %s %s: status %d, want 200", rt.method, rt.path, ro.Code)
		}
		if anon := rw.do(rt.method, rt.path, "", url.Values{}); anon.Code != http.StatusSeeOther || anon.Header().Get("Location") != "/login" {
			t.Errorf("anonymous %s %s: status %d, want redirect to /login", rt.method, rt.path, anon.Code)
		}
	}
	// the read-only requests above must not have changed anything
	if got, _ := rw.Users.FindById(2); got == nil {
		t.Error("read-only session deleted a user")
	}
	if rw.Ctrl.manager.ArchiveRepo != nil {
		if _, archived, err := rw.Ctrl.loadWorkflow(arch); err != nil || !archived {
			t.Errorf("archived workflow was restored by a read-only session (archived=%v err=%v)", archived, err)
		}
	}
	// an admin gets through every route (the admin requests run last because some of them change data)
	for _, rt := range routes {
		if ad := rw.do(rt.method, rt.path, "sess-admin", url.Values{}); ad.Code == http.StatusForbidden || ad.Code == http.StatusSeeOther && ad.Header().Get("Location") == "/login" {
			t.Errorf("admin %s %s: status %d", rt.method, rt.path, ad.Code)
		}
	}
}

func TestNavHidesUsersAndSettingsFromReadOnly(t *testing.T) {
	rw := newRoleWeb(t)
	live := rw.seedWorkflow(t, "ext-live")
	pages := []string{"/", "/search", "/executors", "/definitions", "/details/" + strconv.FormatInt(live, 10)}
	for _, p := range pages {
		ro := rw.do("GET", p, "sess-ro", nil).Body.String()
		if strings.Contains(ro, `href="/users"`) || strings.Contains(ro, `href="/settings"`) {
			t.Errorf("read-only %s shows Users or Settings link", p)
		}
		if !strings.Contains(ro, `href="/search"`) || !strings.Contains(ro, `href="/definitions"`) {
			t.Errorf("read-only %s lost its other nav links", p)
		}
		ad := rw.do("GET", p, "sess-admin", nil).Body.String()
		if !strings.Contains(ad, `href="/users"`) || !strings.Contains(ad, `href="/settings"`) {
			t.Errorf("admin %s is missing the Users or Settings link", p)
		}
	}
}

func TestCreateButtonsHiddenFromReadOnly(t *testing.T) {
	rw := newRoleWeb(t)
	ro := rw.do("GET", "/definitions", "sess-ro", nil).Body.String()
	if strings.Contains(ro, "/definitions/DemoWorkflow/create") {
		t.Error("read-only definitions page links to create")
	}
	if !strings.Contains(rw.do("GET", "/definitions", "sess-admin", nil).Body.String(), `href="/definitions/DemoWorkflow/create"`) {
		t.Error("admin definitions page lacks the create link")
	}
	if strings.Contains(rw.do("GET", "/definitions/DemoWorkflow", "sess-ro", nil).Body.String(), "/create") {
		t.Error("read-only definition fragment links to create")
	}
	if !strings.Contains(rw.do("GET", "/definitions/DemoWorkflow", "sess-admin", nil).Body.String(), `href="/definitions/DemoWorkflow/create"`) {
		t.Error("admin definition fragment lacks the create link")
	}
}

func TestDetailsControlsByRole(t *testing.T) {
	rw := newRoleWeb(t)
	live := rw.seedWorkflow(t, "ext-live")
	arch := rw.seedWorkflow(t, "ext-arch")
	rw.archiveWorkflow(t, arch)
	l, a := "/details/"+strconv.FormatInt(live, 10), "/details/"+strconv.FormatInt(arch, 10)

	ro := rw.do("GET", l, "sess-ro", nil).Body.String()
	for _, id := range []string{`id="updateStateForm"`, `id="updateVarForm"`, `id="tab-btn-updatevar"`, `id="tab-updatevar"`} {
		if strings.Contains(ro, id) {
			t.Errorf("read-only live details contains %s", id)
		}
	}
	if !strings.Contains(ro, `id="tab-btn-actions"`) {
		t.Error("read-only live details lost the actions tab")
	}
	ad := rw.do("GET", l, "sess-admin", nil).Body.String()
	for _, id := range []string{`id="updateStateForm"`, `id="updateVarForm"`, `id="tab-btn-updatevar"`} {
		if !strings.Contains(ad, id) {
			t.Errorf("admin live details lacks %s", id)
		}
	}

	roA := rw.do("GET", a, "sess-ro", nil).Body.String()
	if strings.Contains(roA, `id="restoreForm"`) || strings.Contains(roA, "/restore") {
		t.Error("read-only archived details shows the restore button")
	}
	if !strings.Contains(roA, "read only") {
		t.Error("archived banner missing for read-only user")
	}
	if !strings.Contains(rw.do("GET", a, "sess-admin", nil).Body.String(), `id="restoreForm"`) {
		t.Error("admin archived details lacks the restore button")
	}
}

func TestUserFormsHaveRoleSelect(t *testing.T) {
	rw := newRoleWeb(t)
	create := rw.do("GET", "/users/create", "sess-admin", nil).Body.String()
	if !strings.Contains(create, `id="role"`) || !strings.Contains(create, `<option value="READ_ONLY" selected>`) {
		t.Errorf("create form lacks role select defaulting to read only")
	}
	ro, _ := rw.Users.FindByUsername("viewer")
	edit := rw.do("GET", "/users/"+strconv.FormatInt(ro.ID, 10)+"/edit", "sess-admin", nil).Body.String()
	if !strings.Contains(edit, `<option value="READ_ONLY" selected>`) || strings.Contains(edit, `<option value="ADMIN" selected>`) {
		t.Errorf("edit form does not preselect the user's role")
	}
	list := rw.do("GET", "/users", "sess-admin", nil).Body.String()
	if !strings.Contains(list, "Read only") || !strings.Contains(list, ">Role</th>") {
		t.Error("users list does not show roles")
	}
}

func TestCreateUserWithRole(t *testing.T) {
	rw := newRoleWeb(t)
	w := rw.do("POST", "/users/create", "sess-admin", url.Values{"username": {"newro"}, "password": {"pw"}, "role": {"READ_ONLY"}, "enabled": {"on"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if u, _ := rw.Users.FindByUsername("newro"); u == nil || u.Role != domain.RoleReadOnly {
		t.Errorf("stored %+v", u)
	}
	for _, bad := range []string{"", "ROOT", "admin"} {
		w := rw.do("POST", "/users/create", "sess-admin", url.Values{"username": {"bad" + bad}, "password": {"pw"}, "role": {bad}})
		if w.Code != http.StatusBadRequest {
			t.Errorf("role %q: status %d, want 400", bad, w.Code)
		}
		if u, _ := rw.Users.FindByUsername("bad" + bad); u != nil {
			t.Errorf("role %q persisted a user", bad)
		}
	}
}

func TestEditUserChangesRoleAndDemotionIsImmediate(t *testing.T) {
	rw := newRoleWeb(t)
	boss, _ := rw.Users.FindByUsername("boss")
	// seeded admin stays an enabled admin, so boss may be demoted
	w := rw.do("POST", "/users/"+strconv.FormatInt(boss.ID, 10)+"/edit", "sess-admin",
		url.Values{"username": {"boss"}, "role": {"READ_ONLY"}, "enabled": {"on"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if got := rw.do("GET", "/users", "sess-admin", nil); got.Code != http.StatusForbidden {
		t.Errorf("demoted admin's existing session still reaches /users: %d", got.Code)
	}
}

func TestLastEnabledAdminIsProtected(t *testing.T) {
	rw := newRoleWeb(t)
	// make "boss" the only enabled admin by disabling the seeded one
	if err := rw.Users.UpdateUser(1, "admin", sql.NullString{}, sql.NullBool{Bool: false, Valid: true}, domain.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	boss, _ := rw.Users.FindByUsername("boss")
	bid := strconv.FormatInt(boss.ID, 10)

	cases := map[string]url.Values{
		"demote":  {"username": {"boss"}, "role": {"READ_ONLY"}, "enabled": {"on"}},
		"disable": {"username": {"boss"}, "role": {"ADMIN"}},
	}
	for name, form := range cases {
		w := rw.do("POST", "/users/"+bid+"/edit", "sess-admin", form)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "cannot remove the last enabled admin") {
			t.Errorf("%s: status %d body %s", name, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `id="role"`) {
			t.Errorf("%s: the edit form was not re-rendered", name)
		}
		got, _ := rw.Users.FindById(boss.ID)
		if got.Role != domain.RoleAdmin || !got.Enabled.Bool {
			t.Errorf("%s changed the last admin: %+v", name, got)
		}
	}
	// delete through the account's own API key (the console refuses self-deletion only for cookie sessions)
	if _, err := rw.DB.Exec(`UPDATE users SET api_key = 'key-boss' WHERE id = ?`, boss.ID); err != nil {
		t.Fatal(err)
	}
	delReq := httptest.NewRequest("POST", "/users/"+bid+"/delete", nil)
	delReq.Header.Set("X-API-Key", "key-boss")
	w := httptest.NewRecorder()
	rw.mux.ServeHTTP(w, delReq)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "cannot remove the last enabled admin") {
		t.Errorf("delete: status %d body %s", w.Code, w.Body.String())
	}
	if got, _ := rw.Users.FindById(boss.ID); got == nil {
		t.Error("last admin was deleted")
	}
	// keeping the admin role while changing other fields is fine
	if w := rw.do("POST", "/users/"+bid+"/edit", "sess-admin", url.Values{"username": {"boss2"}, "role": {"ADMIN"}, "enabled": {"on"}}); w.Code != http.StatusSeeOther {
		t.Errorf("harmless edit: status %d", w.Code)
	}
	// a second enabled admin lifts the protection
	if _, err := rw.Users.Save(&domain.User{Username: "second", Password: "x", Role: domain.RoleAdmin, Enabled: sql.NullBool{Bool: true, Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if w := rw.do("POST", "/users/"+bid+"/edit", "sess-admin", cases["demote"]); w.Code != http.StatusSeeOther {
		t.Errorf("demote with a second admin: status %d", w.Code)
	}
}

func TestMissingIsAdminHidesAdminLinks(t *testing.T) {
	// A handler called without RequireAuth in front (no role in the context) must render the restricted view.
	tw := newTestWeb(t)
	w := httptest.NewRecorder()
	tw.Ctrl.handler(w, httptest.NewRequest("GET", "/", nil))
	if strings.Contains(w.Body.String(), `href="/users"`) || strings.Contains(w.Body.String(), `href="/settings"`) {
		t.Error("nav shows admin links without a role in the context")
	}
}
