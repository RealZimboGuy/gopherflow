package common

import (
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

// CheckArchivedLookupByExternalID archives two workflows that once shared an external id (the second
// created after the first ended) and checks the archive lookup returns the newer one.
func CheckArchivedLookupByExternalID(t *testing.T, db *sql.DB) {
	t.Helper()
	clock := core.NewRealClock()
	repo := repository.NewWorkflowRepository(db, clock)
	archive := repository.NewArchiveRepository(db, clock)
	old := time.Now().UTC().Add(-90 * 24 * time.Hour)
	var ids []int64
	for i := 0; i < 2; i++ {
		insertDue(t, db, "InstantWorkflow", "lookup-ext", old)
		var id int64
		if err := db.QueryRow(`SELECT id FROM workflow WHERE external_id = 'lookup-ext'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if err := repo.UpdateWorkflowStatus(id, "FINISHED"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`UPDATE workflow SET modified = `+bindVar(1)+` WHERE id = `+bindVar(2), old.Format("2006-01-02 15:04:05.000"), id); err != nil {
			t.Fatal(err)
		}
		if n, err := archive.ArchiveBatch("default", time.Now().UTC().Add(-30*24*time.Hour), 10); err != nil || n != 1 {
			t.Fatalf("ArchiveBatch = %d, %v", n, err)
		}
		ids = append(ids, id)
	}
	wf, err := archive.FindArchivedByExternalID("lookup-ext")
	if err != nil || wf.ID != ids[1] || !wf.Archived.Valid {
		t.Fatalf("FindArchivedByExternalID = %+v, %v; want archived workflow %d", wf, err, ids[1])
	}
	if _, err := archive.FindArchivedByExternalID("absent"); err != sql.ErrNoRows {
		t.Errorf("absent: err = %v, want sql.ErrNoRows", err)
	}
}

// bindVar is the n-th bind placeholder for the engine in GFLOW_DATABASE_TYPE.
func bindVar(n int) string {
	if os.Getenv("GFLOW_DATABASE_TYPE") == "POSTGRES" {
		return fmt.Sprintf("$%d", n)
	}
	return "?"
}
