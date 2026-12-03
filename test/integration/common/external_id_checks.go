package common

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sync"
	"testing"

	"github.com/RealZimboGuy/gopherflow/internal/migrations"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// MigrateTo moves the database at dbURL to exactly version, up or down, using the embedded migrations in folder
// (postgres, mysql or sqllite3). The caller imports the matching golang-migrate database driver.
func MigrateTo(t *testing.T, folder, dbURL string, version uint) {
	t.Helper()
	sub, err := fs.Sub(migrations.FS, folder)
	if err != nil {
		t.Fatalf("migrations sub fs: %v", err)
	}
	source, err := iofs.New(sub, ".")
	if err != nil {
		t.Fatalf("iofs source: %v", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, dbURL)
	if err != nil {
		t.Fatalf("migrate init: %v", err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Migrate(version); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate to %d: %v", version, err)
	}
}

// MigrateUp applies every embedded migration in folder to the database at dbURL.
func MigrateUp(t *testing.T, folder, dbURL string) {
	t.Helper()
	sub, err := fs.Sub(migrations.FS, folder)
	if err != nil {
		t.Fatalf("migrations sub fs: %v", err)
	}
	source, err := iofs.New(sub, ".")
	if err != nil {
		t.Fatalf("iofs source: %v", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", source, dbURL)
	if err != nil {
		t.Fatalf("migrate init: %v", err)
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil && err != migrate.ErrNoChange {
		t.Fatalf("migrate up: %v", err)
	}
}

// CheckDuplicateExternalIDMigration puts the schema at 000006, inserts three live workflows sharing an external
// id, then runs 000007. The migration must succeed, keep every row, leave the lowest id with the original
// external id and rename the others to <external id>#dup-<id>.
func CheckDuplicateExternalIDMigration(t *testing.T, db *sql.DB, migrateTo func(version uint)) {
	t.Helper()
	migrateTo(6)
	for i := 0; i < 3; i++ {
		if _, err := db.Exec(`INSERT INTO workflow (status, execution_count, retry_count, executor_group, workflow_type, external_id, business_key, state)
			VALUES ('FINISHED', 0, 0, 'default', 'QuickWorkflow', 'dup-x', 'bk', 'Done')`); err != nil {
			t.Fatalf("insert duplicate %d: %v", i, err)
		}
	}
	migrateTo(7)

	rows, err := db.Query(`SELECT id, external_id FROM workflow WHERE external_id LIKE 'dup-x%' ORDER BY id`)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	defer rows.Close()
	var got []string
	var ids []int64
	for rows.Next() {
		var id int64
		var ext string
		if err := rows.Scan(&id, &ext); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
		got = append(got, ext)
	}
	if len(got) != 3 {
		t.Fatalf("rows after migration = %v, want 3", got)
	}
	want := []string{"dup-x", fmt.Sprintf("dup-x#dup-%d", ids[1]), fmt.Sprintf("dup-x#dup-%d", ids[2])}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d external id = %q, want %q", ids[i], got[i], want[i])
		}
	}
}

// CheckConcurrentCreateSameExternalID fires 20 creates with one external id at once. Every call must succeed
// and return the same workflow id, and the table must hold exactly one row for it.
func CheckConcurrentCreateSameExternalID(t *testing.T, db *sql.DB, baseURL, workflowType string) {
	t.Helper()
	body, _ := json.Marshal(models.CreateWorkflowRequest{ExternalID: "same-ext", ExecutorGroup: "default", WorkflowType: workflowType, BusinessKey: "bk-same"})
	const n = 20
	ids := make([]int64, n)
	codes := make([]int, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			req, _ := http.NewRequest("POST", baseURL+"/api/workflows", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-API-Key", testAPIKey)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			codes[i] = resp.StatusCode
			var out models.CreateWorkflowResponse
			_ = json.NewDecoder(resp.Body).Decode(&out)
			ids[i] = out.ID
		}(i)
	}
	close(start)
	wg.Wait()
	for i := 0; i < n; i++ {
		if codes[i] != http.StatusOK {
			t.Errorf("create %d: status %d, want 200", i, codes[i])
		}
		if ids[i] != ids[0] {
			t.Errorf("create %d returned id %d, want %d", i, ids[i], ids[0])
		}
	}
	var count int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE external_id = 'same-ext'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("rows with external id same-ext = %d, want 1", count)
	}
}
