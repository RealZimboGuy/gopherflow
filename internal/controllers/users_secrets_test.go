package controllers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// The users API must never return password hashes or session ids. API keys
// are still returned.
func TestUsersAPIOmitsPasswordHashAndSessionID(t *testing.T) {
	uc, rc := newUsersController(t)

	admin, err := rc.Users.FindByUsername("admin")
	if err != nil {
		t.Fatalf("find seeded admin: %v", err)
	}
	if admin.Password == "" || !admin.SessionID.Valid || admin.SessionID.String == "" {
		t.Fatalf("seeded admin should have a password hash and a session id to leak")
	}

	assertNoSecrets := func(t *testing.T, body string) {
		t.Helper()
		for _, secret := range []string{admin.Password, admin.SessionID.String} {
			if strings.Contains(body, secret) {
				t.Errorf("response contains a secret value %q", secret)
			}
		}
		var decoded any
		if err := json.Unmarshal([]byte(body), &decoded); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		users, ok := decoded.([]any)
		if !ok {
			users = []any{decoded}
		}
		for _, u := range users {
			fields := u.(map[string]any)
			for _, key := range []string{"password", "sessionId"} {
				if _, present := fields[key]; present {
					t.Errorf("response has field %q, want it omitted", key)
				}
			}
			if _, present := fields["username"]; !present {
				t.Errorf("response is missing username: %v", fields)
			}
		}
	}

	t.Run("list", func(t *testing.T) {
		w := httptest.NewRecorder()
		uc.handleGetUsers(w, httptest.NewRequest(http.MethodGet, "/api/users", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		assertNoSecrets(t, w.Body.String())
		if !strings.Contains(w.Body.String(), admin.ApiKey.String) {
			t.Errorf("api key should still be returned")
		}
	})

	t.Run("get by id", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/users/1", nil)
		req.SetPathValue("id", strconv.FormatInt(admin.ID, 10))
		w := httptest.NewRecorder()
		uc.handleGetUserById(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body %s", w.Code, w.Body.String())
		}
		assertNoSecrets(t, w.Body.String())
	})

	t.Run("create", func(t *testing.T) {
		body := bytes.NewBufferString(`{"username":"nosecrets","password":"s3cret"}`)
		w := httptest.NewRecorder()
		uc.handleCreateUser(w, httptest.NewRequest(http.MethodPost, "/api/users", body))
		if w.Code != http.StatusCreated && w.Code != http.StatusOK {
			t.Fatalf("status = %d; body %s", w.Code, w.Body.String())
		}
		assertNoSecrets(t, w.Body.String())
		if strings.Contains(w.Body.String(), "s3cret") {
			t.Errorf("response echoes the plaintext password")
		}
	})
}
