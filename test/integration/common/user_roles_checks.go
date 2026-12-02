package common

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
)

// RunUserRoleChecks verifies the admin and read-only roles against a started
// app on this database: the seeded admin is ADMIN, an admin creates a
// READ_ONLY user through the API, and that user's API key can search but is
// refused (403) on creating a workflow and on the users API. baseURL is like
// http://localhost:9019.
func RunUserRoleChecks(t *testing.T, db *sql.DB, baseURL string) {
	t.Helper()
	client := &http.Client{Timeout: 15 * time.Second}
	call := func(method, path, key, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, baseURL+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatalf("build %s %s: %v", method, path, err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-API-Key", key)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	// The migration gives every existing user, including the seeded admin, the ADMIN role.
	var seededRole string
	if err := db.QueryRow(`SELECT role FROM users WHERE username = 'admin'`).Scan(&seededRole); err != nil {
		t.Fatalf("read seeded admin role: %v", err)
	}
	if seededRole != "ADMIN" {
		t.Fatalf("seeded admin role = %q, want ADMIN", seededRole)
	}

	// An admin creates a read-only user. The API key is set directly because the API does not accept one.
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	username := "ro-" + suffix
	status, body := call("POST", "/api/users", testAPIKey, fmt.Sprintf(`{"username":%q,"password":"pw-%s","role":"READ_ONLY"}`, username, suffix))
	if status != http.StatusCreated {
		t.Fatalf("create read-only user: status %d body %s", status, body)
	}
	var created struct {
		ID   int64  `json:"id"`
		Role string `json:"role"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.Role != "READ_ONLY" {
		t.Fatalf("create response %s (err %v), want role READ_ONLY", body, err)
	}
	roKey := "key-ro-" + suffix
	setKey := `UPDATE users SET api_key = ? WHERE id = ?`
	if config.GetSystemSettingString(config.DATABASE_TYPE) == config.DATABASE_TYPE_POSTGRES {
		setKey = `UPDATE users SET api_key = $1 WHERE id = $2`
	}
	if _, err := db.Exec(setKey, roKey, created.ID); err != nil {
		t.Fatalf("set api key: %v", err)
	}

	// An omitted role means ADMIN, so existing API clients keep working.
	status, body = call("POST", "/api/users", testAPIKey, fmt.Sprintf(`{"username":"adm-%s","password":"pw"}`, suffix))
	if status != http.StatusCreated || !strings.Contains(body, `"role":"ADMIN"`) {
		t.Fatalf("create user without role: status %d body %s, want 201 with role ADMIN", status, body)
	}
	if status, _ = call("POST", "/api/users", testAPIKey, fmt.Sprintf(`{"username":"bad-%s","password":"pw","role":"ROOT"}`, suffix)); status != http.StatusBadRequest {
		t.Fatalf("unknown role: status %d, want 400", status)
	}

	// Read-only: reads are allowed.
	for _, rt := range [][3]string{
		{"POST", "/api/workflows/search", `{}`},
		{"GET", "/api/definitions", ``},
		{"GET", "/api/executors", ``},
	} {
		if status, body := call(rt[0], rt[1], roKey, rt[2]); status != http.StatusOK {
			t.Errorf("read-only %s %s: status %d body %s, want 200", rt[0], rt[1], status, body)
		}
	}
	// Read-only: everything that changes data or touches users is refused.
	createBody := fmt.Sprintf(`{"externalId":"ro-denied-%s","executorGroup":"default","workflowType":"QuickWorkflow","businessKey":"bk","stateVars":{}}`, suffix)
	for _, rt := range [][3]string{
		{"POST", "/api/workflows", createBody},
		{"POST", "/api/createAndWait", createBody},
		{"POST", "/api/workflows/1/state", `{"state":"Finish"}`},
		{"POST", "/api/workflows/1/restore", `{}`},
		{"GET", "/api/users", ``},
		{"POST", "/api/users", `{"username":"x","password":"y"}`},
		{"DELETE", "/api/users/" + fmt.Sprint(created.ID), ``},
	} {
		status, body := call(rt[0], rt[1], roKey, rt[2])
		if status != http.StatusForbidden || !strings.Contains(body, "Forbidden: read-only user") {
			t.Errorf("read-only %s %s: status %d body %q, want 403 Forbidden: read-only user", rt[0], rt[1], status, body)
		}
	}
	var denied int
	row := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE external_id LIKE 'ro-denied-%'`)
	if err := row.Scan(&denied); err != nil || denied != 0 {
		t.Errorf("workflows created by the read-only key: %d (err %v)", denied, err)
	}

	// The admin key still works everywhere, and a demotion applies on the very next request.
	if status, _ := call("GET", "/api/users", testAPIKey, ``); status != http.StatusOK {
		t.Errorf("admin GET /api/users: status %d, want 200", status)
	}
	if status, body := call("DELETE", "/api/users/"+fmt.Sprint(created.ID), testAPIKey, ``); status != http.StatusNoContent {
		t.Errorf("admin delete read-only user: status %d body %s", status, body)
	}
	if status, _ := call("POST", "/api/workflows/search", roKey, `{}`); status != http.StatusUnauthorized {
		t.Errorf("deleted user's key: status %d, want 401", status)
	}
}
