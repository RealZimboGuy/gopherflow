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
	"golang.org/x/crypto/bcrypt"
)

// seedPasswordUser adds a user with a real bcrypt password, a session and an API key.
func seedPasswordUser(t *testing.T, rw *roleWeb, name, role, password, session string) int64 {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	id, err := rw.Users.Save(&domain.User{Username: name, Password: string(hash), Role: role,
		Enabled: sql.NullBool{Bool: true, Valid: true}, ApiKey: sql.NullString{String: "key-" + name, Valid: true}})
	if err != nil {
		t.Fatal(err)
	}
	if err := rw.Users.UpdateSession(id, session, time.Now().Add(time.Hour).UTC()); err != nil {
		t.Fatal(err)
	}
	return id
}

func passwordIs(t *testing.T, rw *roleWeb, id int64, password string) bool {
	t.Helper()
	u, err := rw.Users.FindById(id)
	if err != nil || u == nil {
		t.Fatalf("FindById(%d): %v", id, err)
	}
	return bcrypt.CompareHashAndPassword([]byte(u.Password), []byte(password)) == nil
}

func changeForm(current, newPw, confirm string) url.Values {
	return url.Values{"current": {current}, "new": {newPw}, "confirm": {confirm}}
}

func TestChangeOwnPassword(t *testing.T) {
	rw := newRoleWeb(t)
	id := seedPasswordUser(t, rw, "reader", domain.RoleReadOnly, "old-password", "sess-reader")

	if page := rw.do("GET", "/account/password", "sess-reader", nil); page.Code != http.StatusOK {
		t.Fatalf("GET status = %d", page.Code)
	}
	w := rw.do("POST", "/account/password", "sess-reader", changeForm("old-password", "new-password", "new-password"))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/password?ok=1" {
		t.Fatalf("status = %d location %q, want 303 to /account/password?ok=1", w.Code, w.Header().Get("Location"))
	}
	if !passwordIs(t, rw, id, "new-password") {
		t.Error("new password was not stored")
	}
	if ok := rw.do("GET", "/account/password?ok=1", "sess-reader", nil); !strings.Contains(ok.Body.String(), "Password changed") {
		t.Error("success page lacks the confirmation")
	}
}

func TestChangeOwnPasswordWrongCurrent(t *testing.T) {
	rw := newRoleWeb(t)
	id := seedPasswordUser(t, rw, "reader", domain.RoleReadOnly, "old-password", "sess-reader")

	w := rw.do("POST", "/account/password", "sess-reader", changeForm("wrong", "new-password", "new-password"))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Current password is incorrect") {
		t.Fatalf("status = %d, body lacks the error", w.Code)
	}
	if !passwordIs(t, rw, id, "old-password") {
		t.Error("password changed despite a wrong current password")
	}
}

func TestChangeOwnPasswordMismatch(t *testing.T) {
	rw := newRoleWeb(t)
	id := seedPasswordUser(t, rw, "reader", domain.RoleReadOnly, "old-password", "sess-reader")

	w := rw.do("POST", "/account/password", "sess-reader", changeForm("old-password", "new-password", "other-password"))
	if !strings.Contains(w.Body.String(), "New passwords do not match") {
		t.Fatalf("status = %d, body lacks the mismatch error", w.Code)
	}
	if !passwordIs(t, rw, id, "old-password") {
		t.Error("password changed despite a mismatch")
	}
}

func TestChangeOwnPasswordTooShort(t *testing.T) {
	rw := newRoleWeb(t)
	id := seedPasswordUser(t, rw, "reader", domain.RoleReadOnly, "old-password", "sess-reader")

	w := rw.do("POST", "/account/password", "sess-reader", changeForm("old-password", "short", "short"))
	if !strings.Contains(w.Body.String(), "at least 8 characters") {
		t.Fatalf("status = %d, body lacks the length error", w.Code)
	}
	if !passwordIs(t, rw, id, "old-password") {
		t.Error("password changed despite being too short")
	}
}

func TestAdminSetsUserPassword(t *testing.T) {
	rw := newRoleWeb(t)
	id := seedPasswordUser(t, rw, "reader", domain.RoleReadOnly, "old-password", "sess-reader")
	path := "/users/" + itoa(id) + "/edit"
	base := url.Values{"username": {"reader"}, "apiKey": {"key-reader"}, "role": {domain.RoleReadOnly}, "enabled": {"on"}}

	blank := url.Values{}
	for k, v := range base {
		blank[k] = v
	}
	blank.Set("password", "")
	if w := rw.do("POST", path, "sess-admin", blank); w.Code != http.StatusSeeOther {
		t.Fatalf("blank password save: status %d %s", w.Code, w.Body.String())
	}
	if !passwordIs(t, rw, id, "old-password") {
		t.Error("blank password field changed the password")
	}

	set := url.Values{}
	for k, v := range base {
		set[k] = v
	}
	set.Set("password", "admin-chosen")
	if w := rw.do("POST", path, "sess-admin", set); w.Code != http.StatusSeeOther {
		t.Fatalf("set password save: status %d %s", w.Code, w.Body.String())
	}
	if !passwordIs(t, rw, id, "admin-chosen") {
		t.Error("admin-set password was not stored")
	}

	if page := rw.do("GET", path, "sess-admin", nil).Body.String(); !strings.Contains(page, `name="password"`) {
		t.Error("edit form has no password field")
	}
}

func TestApiKeyOnlyUserCannotUsePasswordPage(t *testing.T) {
	rw := newRoleWeb(t)
	id := seedPasswordUser(t, rw, "reader", domain.RoleReadOnly, "old-password", "sess-reader")

	req := httptest.NewRequest("POST", "/account/password", strings.NewReader(changeForm("old-password", "new-password", "new-password").Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-API-Key", "key-reader")
	w := httptest.NewRecorder()
	rw.mux.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if !passwordIs(t, rw, id, "old-password") {
		t.Error("API key request changed the password")
	}
}

func TestNavHasChangePasswordForEveryRole(t *testing.T) {
	rw := newRoleWeb(t)
	for _, sess := range []string{"sess-ro", "sess-admin"} {
		if body := rw.do("GET", "/", sess, nil).Body.String(); !strings.Contains(body, `href="/account/password"`) {
			t.Errorf("%s: nav lacks the Change password link", sess)
		}
	}
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }
