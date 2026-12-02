package repository

import (
	"database/sql"
	"fmt"
	"testing"
	"time"
)

const day = 24 * time.Hour

// insertWF inserts a workflow row directly with explicit status, group, modified and parent.
func insertWF(t *testing.T, db *sql.DB, status, group string, modified time.Time, parent int64) int64 {
	t.Helper()
	var p interface{}
	if parent != 0 {
		p = parent
	}
	res, err := db.Exec(`INSERT INTO workflow (status, execution_count, retry_count, created, modified, executor_group, workflow_type, external_id, business_key, state, parent_workflow_id)
		VALUES (?, 0, 0, ?, ?, ?, 'T', 'ext', 'bk', 'End', ?)`,
		status, formatDateInDatabase(modified), formatDateInDatabase(modified), group, p)
	if err != nil {
		t.Fatalf("insert workflow: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

func insertActions(t *testing.T, db *sql.DB, wfID int64, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := db.Exec(`INSERT INTO workflow_actions (workflow_id, execution_count, retry_count, type, name, text, date_time) VALUES (?, 0, 0, 'INFO', 'a', 't', ?)`,
			wfID, formatDateInDatabase(time.Now())); err != nil {
			t.Fatalf("insert action: %v", err)
		}
	}
}

func count(t *testing.T, db *sql.DB, query string, args ...interface{}) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}

func newArchiveRepo(t *testing.T) (*ArchiveRepository, *sql.DB, *testClock) {
	t.Helper()
	db, clock := newTestDB(t)
	return NewArchiveRepository(db, clock), db, clock
}

func TestArchiveBatchMovesWorkflowAndActions(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	id := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	insertActions(t, db, id, 3)

	n, err := r.ArchiveBatch("default", now.Add(-30*day), 10)
	if err != nil || n != 1 {
		t.Fatalf("ArchiveBatch = %d, %v; want 1", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ? AND archived IS NOT NULL`, id); c != 1 {
		t.Fatalf("archive rows = %d", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, id); c != 3 {
		t.Fatalf("archived actions = %d", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow`); c != 0 {
		t.Fatalf("live workflows = %d", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions`); c != 0 {
		t.Fatalf("live actions = %d", c)
	}
}

func TestArchiveBatchSkipsLiveAndRecent(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	insertWF(t, db, "IN_PROGRESS", "default", now.Add(-40*day), 0)
	insertWF(t, db, "FINISHED", "default", now.Add(-1*day), 0)
	n, err := r.ArchiveBatch("default", now.Add(-30*day), 10)
	if err != nil || n != 0 {
		t.Fatalf("ArchiveBatch = %d, %v; want 0", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow`); c != 2 {
		t.Fatalf("live workflows = %d", c)
	}
}

func TestArchiveBatchTakesFailedAndError(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	insertWF(t, db, "FAILED", "default", now.Add(-40*day), 0)
	insertWF(t, db, "ERROR", "default", now.Add(-40*day), 0)
	n, err := r.ArchiveBatch("default", now.Add(-30*day), 10)
	if err != nil || n != 2 {
		t.Fatalf("ArchiveBatch = %d, %v; want 2", n, err)
	}
}

func TestArchiveBatchParentWaitsForChild(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	parent := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	child := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), parent)
	cutoff := now.Add(-30 * day)

	if n, err := r.ArchiveBatch("default", cutoff, 1); err != nil || n != 1 {
		t.Fatalf("first = %d, %v; want 1", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, child); c != 1 {
		t.Fatalf("child should be archived first")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow WHERE id = ?`, parent); c != 1 {
		t.Fatalf("parent should still be live")
	}
	if n, err := r.ArchiveBatch("default", cutoff, 1); err != nil || n != 1 {
		t.Fatalf("second = %d, %v; want 1", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow`); c != 0 {
		t.Fatalf("live workflows = %d", c)
	}
}

func TestArchiveBatchChildWaitsForRunningParent(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	parent := insertWF(t, db, "IN_PROGRESS", "default", now.Add(-40*day), 0)
	insertWF(t, db, "FINISHED", "default", now.Add(-40*day), parent)
	n, err := r.ArchiveBatch("default", now.Add(-30*day), 10)
	if err != nil || n != 0 {
		t.Fatalf("ArchiveBatch = %d, %v; want 0", n, err)
	}
}

func TestArchiveBatchOtherGroupIgnored(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	insertWF(t, db, "FINISHED", "other", now.Add(-40*day), 0)
	n, err := r.ArchiveBatch("default", now.Add(-30*day), 10)
	if err != nil || n != 0 {
		t.Fatalf("ArchiveBatch = %d, %v; want 0", n, err)
	}
}

func TestArchiveBatchRespectsBatchSize(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	for i := 0; i < 5; i++ {
		insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	}
	for i, want := range []int{2, 2, 1, 0} {
		n, err := r.ArchiveBatch("default", now.Add(-30*day), 2)
		if err != nil || n != want {
			t.Fatalf("call %d = %d, %v; want %d", i, n, err, want)
		}
	}
}

func TestDeleteArchivedBatch(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	ins := func(id int, archived time.Time) {
		if _, err := db.Exec(`INSERT INTO workflow_archive (id, status, executor_group, archived) VALUES (?, 'FINISHED', 'default', ?)`,
			id, formatDateInDatabase(archived)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO workflow_actions_archive (id, workflow_id, name) VALUES (?, ?, 'a')`, id*10, id); err != nil {
			t.Fatal(err)
		}
	}
	ins(1, now.Add(-400*day))
	ins(2, now.Add(-10*day))

	n, err := r.DeleteArchivedBatch("default", now.Add(-365*day), 10)
	if err != nil || n != 1 {
		t.Fatalf("DeleteArchivedBatch = %d, %v; want 1", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = 1`); c != 0 {
		t.Fatal("old row not deleted")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = 1`); c != 0 {
		t.Fatal("old actions not deleted")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = 2`); c != 1 {
		t.Fatal("recent row removed")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = 2`); c != 1 {
		t.Fatal("recent actions removed")
	}
}

func TestTrimActionsKeepsNewest(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	big := insertWF(t, db, "IN_PROGRESS", "default", now, 0)
	small := insertWF(t, db, "IN_PROGRESS", "default", now, 0)
	insertActions(t, db, big, 12)
	insertActions(t, db, small, 3)

	if n, err := r.TrimActions("default", 0, 10); err != nil || n != 0 {
		t.Fatalf("maxActions 0 = %d, %v; want 0", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions`); c != 15 {
		t.Fatalf("actions after no-op = %d", c)
	}

	n, err := r.TrimActions("default", 5, 10)
	if err != nil || n != 7 {
		t.Fatalf("TrimActions = %d, %v; want 7", n, err)
	}
	rows, err := db.Query(`SELECT id FROM workflow_actions WHERE workflow_id = ? ORDER BY id`, big)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []int
	for rows.Next() {
		var id int
		_ = rows.Scan(&id)
		got = append(got, id)
	}
	if fmt.Sprint(got) != "[8 9 10 11 12]" {
		t.Fatalf("remaining ids = %v", got)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, small); c != 3 {
		t.Fatalf("small workflow actions = %d", c)
	}
}
