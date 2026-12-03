package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

const day = 24 * time.Hour

// insertWF inserts a workflow row directly with explicit status, group, modified and parent.
// insertWFSeq numbers the external ids insertWF hands out once "ext" is taken.
var insertWFSeq int

func insertWF(t *testing.T, db *sql.DB, status, group string, modified time.Time, parent int64) int64 {
	t.Helper()
	var p interface{}
	if parent != 0 {
		p = parent
	}
	// External ids are unique among live rows: the first live row gets "ext", which the restore tests rely on
	// once the others are archived; any row inserted while "ext" is taken gets a numbered one.
	ext := "ext"
	var taken int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE external_id = 'ext'`).Scan(&taken); err != nil {
		t.Fatalf("count ext: %v", err)
	}
	if taken > 0 {
		insertWFSeq++
		ext = fmt.Sprintf("ext-%d", insertWFSeq)
	}
	res, err := db.Exec(`INSERT INTO workflow (status, execution_count, retry_count, created, modified, executor_group, workflow_type, external_id, business_key, state, parent_workflow_id)
		VALUES (?, 0, 0, ?, ?, ?, 'T', ?, 'bk', 'End', ?)`,
		status, formatDateInDatabase(modified), formatDateInDatabase(modified), group, ext, p)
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

func TestMoveToArchiveSkipsRevivedWorkflow(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	a := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	b := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	insertActions(t, db, a, 2)
	insertActions(t, db, b, 2)
	if _, err := db.Exec(`UPDATE workflow SET status = 'IN_PROGRESS' WHERE id = ?`, b); err != nil {
		t.Fatal(err)
	}
	n, err := r.moveToArchive([]int64{a, b}, now.Add(-30*day))
	if err != nil || n != 1 {
		t.Fatalf("moveToArchive = %d, %v; want 1", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow WHERE id = ?`, b); c != 1 {
		t.Fatal("revived workflow not live")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, b); c != 2 {
		t.Fatal("revived workflow actions missing")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, b); c != 0 {
		t.Fatal("revived workflow archived")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, b); c != 0 {
		t.Fatal("revived workflow actions archived")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, a); c != 1 {
		t.Fatal("other workflow not archived")
	}
}

func dumpRows(t *testing.T, db *sql.DB, query string, args ...interface{}) string {
	t.Helper()
	rows, err := db.Query(query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	var out string
	for rows.Next() {
		vals := make([]interface{}, len(cols))
		ptrs := make([]interface{}, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%v\n", vals)
	}
	return out
}

func TestArchiveBatchPreservesColumns(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	parent := insertWF(t, db, "FINISHED", "default", now.Add(-50*day), 0)
	res, err := db.Exec(`INSERT INTO workflow (status, execution_count, retry_count, created, modified, next_activation, started, executor_id, executor_group, workflow_type, external_id, business_key, state, state_vars, parent_workflow_id)
		VALUES ('ERROR', 7, 3, ?, ?, ?, ?, 9, 'default', 'MyType', 'ext-1', 'bk-1', 'Boom', '{"a":1}', ?)`,
		formatDateInDatabase(now.Add(-60*day)), formatDateInDatabase(now.Add(-40*day)),
		formatDateInDatabase(now.Add(-39*day)), formatDateInDatabase(now.Add(-59*day)), parent)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	for i := 0; i < 2; i++ {
		if _, err := db.Exec(`INSERT INTO workflow_actions (workflow_id, execution_count, executor_id, retry_count, type, name, text, date_time) VALUES (?, ?, 4, 2, 'ERROR', ?, 'some text', ?)`,
			id, i+1, fmt.Sprintf("act%d", i), formatDateInDatabase(now.Add(-40*day))); err != nil {
			t.Fatal(err)
		}
	}
	const wfq = `SELECT id, status, execution_count, retry_count, created, modified, next_activation, started, executor_id, executor_group, workflow_type, external_id, business_key, state, state_vars, parent_workflow_id FROM %s WHERE id = ?`
	const acq = `SELECT id, workflow_id, execution_count, executor_id, retry_count, type, name, text, date_time FROM %s WHERE workflow_id = ? ORDER BY id`
	wfBefore := dumpRows(t, db, fmt.Sprintf(wfq, "workflow"), id)
	acBefore := dumpRows(t, db, fmt.Sprintf(acq, "workflow_actions"), id)

	// the parent is blocked by the live child; only the child moves.
	if n, err := r.ArchiveBatch("default", now.Add(-30*day), 1); err != nil || n != 1 {
		t.Fatalf("ArchiveBatch = %d, %v", n, err)
	}
	if got := dumpRows(t, db, fmt.Sprintf(wfq, "workflow_archive"), id); got != wfBefore || got == "" {
		t.Fatalf("workflow columns differ:\nbefore %safter %s", wfBefore, got)
	}
	if got := dumpRows(t, db, fmt.Sprintf(acq, "workflow_actions_archive"), id); got != acBefore || got == "" {
		t.Fatalf("action columns differ:\nbefore %safter %s", acBefore, got)
	}
}

func TestArchiveBatchRollsBackOnFailure(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	id := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	insertActions(t, db, id, 3)
	if _, err := db.Exec(`INSERT INTO workflow_archive (id, status, executor_group, archived) VALUES (?, 'FINISHED', 'default', ?)`,
		id, formatDateInDatabase(now)); err != nil {
		t.Fatal(err)
	}
	n, err := r.ArchiveBatch("default", now.Add(-30*day), 10)
	if err == nil || n != 0 {
		t.Fatalf("ArchiveBatch = %d, %v; want error and 0", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow WHERE id = ?`, id); c != 1 {
		t.Fatal("workflow not live after rollback")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, id); c != 3 {
		t.Fatal("actions not live after rollback")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions_archive`); c != 0 {
		t.Fatal("actions leaked into archive")
	}
}

// archiveAll archives everything older than 30 days.
func archiveAll(t *testing.T, r *ArchiveRepository, clock *testClock, want int) {
	t.Helper()
	if n, err := r.ArchiveBatch("default", clock.Now().Add(-30*day), 100); err != nil || n != want {
		t.Fatalf("ArchiveBatch = %d, %v; want %d", n, err, want)
	}
}

func TestSearchArchived(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	wr := NewWorkflowRepository(db, clock)
	id := insertWF(t, db, "FINISHED", "default", clock.Now().Add(-40*day), 0)
	archiveAll(t, r, clock, 1)

	live, err := wr.SearchWorkflows(models.SearchWorkflowRequest{Limit: 10})
	if err != nil || len(*live) != 0 {
		t.Fatalf("live search = %v, %v; want empty", live, err)
	}
	liveID := insertWF(t, db, "IN_PROGRESS", "default", clock.Now(), 0)
	live, err = wr.SearchWorkflows(models.SearchWorkflowRequest{ID: liveID, Limit: 10})
	if err != nil || len(*live) != 1 || (*live)[0].Archived.Valid {
		t.Fatalf("live search = %v, %v; want one row with Archived.Valid false", live, err)
	}
	for name, req := range map[string]models.SearchWorkflowRequest{
		"all":      {},
		"type":     {WorkflowType: "T"},
		"state":    {State: "End"},
		"status":   {Status: "FINISHED"},
		"external": {ExternalID: "ext"},
		"id":       {ID: id},
	} {
		req.Archived, req.Limit = true, 10
		got, err := wr.SearchWorkflows(req)
		if err != nil || len(*got) != 1 {
			t.Fatalf("%s: got %v, %v; want 1", name, got, err)
		}
		if (*got)[0].ID != id || !(*got)[0].Archived.Valid {
			t.Fatalf("%s: wrong row %+v", name, (*got)[0])
		}
	}
	got, _ := wr.SearchWorkflows(models.SearchWorkflowRequest{Archived: true, Status: "ERROR", Limit: 10})
	if len(*got) != 0 {
		t.Fatalf("status filter should exclude, got %d", len(*got))
	}
}

func TestFindArchivedByIDAndActions(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	id := insertWF(t, db, "FINISHED", "default", clock.Now().Add(-40*day), 0)
	insertActions(t, db, id, 3)
	archiveAll(t, r, clock, 1)

	wf, err := r.FindArchivedByID(id)
	if err != nil || wf.ID != id || !wf.Archived.Valid || wf.Status != "FINISHED" {
		t.Fatalf("FindArchivedByID = %+v, %v", wf, err)
	}
	if _, err := r.FindArchivedByID(id + 100); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("absent err = %v; want sql.ErrNoRows", err)
	}
	acts, err := r.FindArchivedActions(id)
	if err != nil || len(*acts) != 3 {
		t.Fatalf("FindArchivedActions = %v, %v", acts, err)
	}
	if (*acts)[0].ID < (*acts)[2].ID {
		t.Fatalf("actions not newest first")
	}
}

func TestFindArchivedChildren(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	old := clock.Now().Add(-40 * day)
	parent := insertWF(t, db, "FINISHED", "default", old, 0)
	c1 := insertWF(t, db, "FINISHED", "default", old, parent)
	c2 := insertWF(t, db, "FINISHED", "default", old, parent)
	insertWF(t, db, "FINISHED", "default", old, 0)
	archiveAll(t, r, clock, 3) // children and the unrelated root; the parent waits for its children
	archiveAll(t, r, clock, 1)

	kids, err := r.FindArchivedChildren(parent)
	if err != nil || len(*kids) != 2 || (*kids)[0].ID != c1 || (*kids)[1].ID != c2 {
		t.Fatalf("FindArchivedChildren = %v, %v", kids, err)
	}
}

func TestLowestLiveID(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	// A row at rest does not count.
	done := insertWF(t, db, "FINISHED", "default", now, 0)
	if _, found, err := r.LowestLiveID("T", "ext"); err != nil || found {
		t.Fatalf("LowestLiveID found a FINISHED row: %v, %v", found, err)
	}
	if _, err := db.Exec(`DELETE FROM workflow WHERE id = ?`, done); err != nil {
		t.Fatal(err)
	}
	live1 := insertWF(t, db, "IN_PROGRESS", "default", now, 0)

	id, found, err := r.LowestLiveID("T", "ext")
	if err != nil || !found || id != live1 {
		t.Fatalf("LowestLiveID = %d, %v, %v; want %d", id, found, err, live1)
	}
	if _, found, _ := r.LowestLiveID("T", "nope"); found {
		t.Fatalf("unexpected match")
	}
}

func TestRestoreRoundTrip(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	id := insertWF(t, db, "FAILED", "default", clock.Now().Add(-40*day), 0)
	insertActions(t, db, id, 2)
	archiveAll(t, r, clock, 1)

	if err := r.Restore(id, "alice"); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	var status, state string
	var modified time.Time
	if err := db.QueryRow(`SELECT status, state, modified FROM workflow WHERE id = ?`, id).Scan(&status, &state, &modified); err != nil {
		t.Fatalf("live row: %v", err)
	}
	if status != "FAILED" {
		t.Fatalf("status = %s", status)
	}
	if d := modified.Sub(clock.Now()); d < -time.Minute || d > time.Minute {
		t.Fatalf("modified = %v, want about %v", modified, clock.Now())
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, id); c != 3 {
		t.Fatalf("actions = %d; want 3", c)
	}
	var name, text string
	if err := db.QueryRow(`SELECT name, text FROM workflow_actions WHERE workflow_id = ? AND type = 'RESTORED'`, id).Scan(&name, &text); err != nil {
		t.Fatalf("RESTORED action: %v", err)
	}
	if name != state || text != "Restored from archive by alice" {
		t.Fatalf("RESTORED = %q / %q", name, text)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive`) + count(t, db, `SELECT COUNT(*) FROM workflow_actions_archive`); c != 0 {
		t.Fatalf("archive not empty: %d", c)
	}
	if n, err := r.ArchiveBatch("default", clock.Now().Add(-30*day), 10); err != nil || n != 0 {
		t.Fatalf("re-archive = %d, %v; want 0", n, err)
	}
}

func TestRestoreRestoresArchivedParent(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	old := clock.Now().Add(-40 * day)
	parent := insertWF(t, db, "FINISHED", "default", old, 0)
	child := insertWF(t, db, "FINISHED", "default", old, parent)
	sibling := insertWF(t, db, "FINISHED", "default", old, parent)
	insertActions(t, db, parent, 1)
	archiveAll(t, r, clock, 2)
	archiveAll(t, r, clock, 1)

	if err := r.Restore(child, "bob"); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow WHERE id IN (?, ?)`, parent, child); c != 2 {
		t.Fatalf("live = %d; want parent and child", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, sibling); c != 1 {
		t.Fatalf("sibling should stay archived")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, parent); c != 1 {
		t.Fatalf("parent actions = %d; want 1 (no RESTORED row)", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ? AND type = 'RESTORED'`, child); c != 1 {
		t.Fatalf("child RESTORED rows = %d", c)
	}
}

func TestRestoreRefusedWhenExternalIDLive(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	id := insertWF(t, db, "FINISHED", "default", clock.Now().Add(-40*day), 0)
	archiveAll(t, r, clock, 1)
	live := insertWF(t, db, "IN_PROGRESS", "default", clock.Now(), 0)

	err := r.Restore(id, "carol")
	var inUse *ExternalIDInUseError
	if !errors.As(err, &inUse) || inUse.WorkflowID != live || inUse.ExternalID != "ext" {
		t.Fatalf("err = %v; want ExternalIDInUseError for %d", err, live)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id); c != 1 {
		t.Fatalf("archive row moved despite refusal")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow`); c != 1 {
		t.Fatalf("live workflows = %d; want 1", c)
	}
}

func TestRestoreNotArchived(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	id := insertWF(t, db, "FINISHED", "default", clock.Now(), 0)
	if err := r.Restore(id, "dave"); !errors.Is(err, ErrNotArchived) {
		t.Fatalf("err = %v; want ErrNotArchived", err)
	}
	if err := r.Restore(id+99, "dave"); !errors.Is(err, ErrNotArchived) {
		t.Fatalf("err = %v; want ErrNotArchived", err)
	}
}

func TestRestoreOrphanDropsParentLink(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	old := clock.Now().Add(-40 * day)
	parent := insertWF(t, db, "FINISHED", "default", old, 0)
	child := insertWF(t, db, "FINISHED", "default", old, parent)
	archiveAll(t, r, clock, 1)
	archiveAll(t, r, clock, 1)
	if _, err := db.Exec(`DELETE FROM workflow_archive WHERE id = ?`, parent); err != nil {
		t.Fatal(err)
	}

	if err := r.Restore(child, "erin"); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow WHERE id = ? AND parent_workflow_id IS NULL`, child); c != 1 {
		t.Fatalf("restored child should have NULL parent")
	}
	var text string
	if err := db.QueryRow(`SELECT text FROM workflow_actions WHERE workflow_id = ? AND type = 'RESTORED'`, child).Scan(&text); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("Restored from archive by erin; parent workflow %d no longer exists", parent); text != want {
		t.Fatalf("text = %q; want %q", text, want)
	}
}

func TestRestoreMultiLevelAncestors(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	old := clock.Now().Add(-40 * day)
	gp := insertWF(t, db, "FINISHED", "default", old, 0)
	p := insertWF(t, db, "FINISHED", "default", old, gp)
	child := insertWF(t, db, "FINISHED", "default", old, p)
	sibling := insertWF(t, db, "FINISHED", "default", old, p)
	archiveAll(t, r, clock, 2)
	archiveAll(t, r, clock, 1)
	archiveAll(t, r, clock, 1)

	if err := r.Restore(child, "fay"); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	for _, id := range []int64{gp, p, child} {
		var modified time.Time
		if err := db.QueryRow(`SELECT modified FROM workflow WHERE id = ?`, id).Scan(&modified); err != nil {
			t.Fatalf("workflow %d not live: %v", id, err)
		}
		if d := modified.Sub(clock.Now()); d < -time.Minute || d > time.Minute {
			t.Fatalf("workflow %d modified = %v", id, modified)
		}
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, sibling); c != 1 {
		t.Fatalf("sibling should stay archived")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive`); c != 1 {
		t.Fatalf("archive rows = %d; want 1", c)
	}
}

func TestRestoreRefusedWhenAncestorExternalIDLive(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	old := clock.Now().Add(-40 * day)
	parent := insertWF(t, db, "FINISHED", "default", old, 0)
	child := insertWF(t, db, "FINISHED", "default", old, parent)
	if _, err := db.Exec(`UPDATE workflow SET external_id = 'child-ext' WHERE id = ?`, child); err != nil {
		t.Fatal(err)
	}
	archiveAll(t, r, clock, 1)
	archiveAll(t, r, clock, 1)
	live := insertWF(t, db, "IN_PROGRESS", "default", clock.Now(), 0) // holds "ext", the parent's id

	err := r.Restore(child, "gus")
	var inUse *ExternalIDInUseError
	if !errors.As(err, &inUse) || inUse.WorkflowID != live || inUse.ExternalID != "ext" {
		t.Fatalf("err = %v; want ExternalIDInUseError for %d", err, live)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive`); c != 2 {
		t.Fatalf("archive rows = %d; want 2", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow`); c != 1 {
		t.Fatalf("live workflows = %d; want 1", c)
	}
}

func TestRestoreRefusedWhenFinishedOtherTypeHoldsExternalID(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	id := insertWF(t, db, "FINISHED", "default", clock.Now().Add(-40*day), 0)
	archiveAll(t, r, clock, 1)
	live := insertWF(t, db, "FINISHED", "default", clock.Now(), 0)
	if _, err := db.Exec(`UPDATE workflow SET workflow_type = 'Other' WHERE id = ?`, live); err != nil {
		t.Fatal(err)
	}

	err := r.Restore(id, "hank")
	var inUse *ExternalIDInUseError
	if !errors.As(err, &inUse) || inUse.WorkflowID != live || inUse.ExternalID != "ext" {
		t.Fatalf("err = %v; want ExternalIDInUseError for %d", err, live)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id); c != 1 {
		t.Fatalf("archive row moved despite refusal")
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow`); c != 1 {
		t.Fatalf("live workflows = %d; want 1", c)
	}
}

func TestReleaseAtRestExternalID(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	done := insertWF(t, db, "FINISHED", "default", clock.Now(), 0) // holds "ext"

	n, err := r.ReleaseAtRestExternalID("T", "ext")
	if err != nil || n != 1 {
		t.Fatalf("ReleaseAtRestExternalID = %d, %v; want 1, nil", n, err)
	}
	var ext string
	if err := db.QueryRow(`SELECT external_id FROM workflow WHERE id = ?`, done).Scan(&ext); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("ext#ended-%d", done); ext != want {
		t.Errorf("external id = %q, want %q", ext, want)
	}

	// A live holder, or one of another type, is never touched.
	live := insertWF(t, db, "IN_PROGRESS", "default", clock.Now(), 0) // takes "ext" again
	if n, err := r.ReleaseAtRestExternalID("T", "ext"); err != nil || n != 0 {
		t.Fatalf("live holder: ReleaseAtRestExternalID = %d, %v; want 0, nil", n, err)
	}
	if n, err := r.ReleaseAtRestExternalID("Other", "ext"); err != nil || n != 0 {
		t.Fatalf("other type: ReleaseAtRestExternalID = %d, %v; want 0, nil", n, err)
	}
	if err := db.QueryRow(`SELECT external_id FROM workflow WHERE id = ?`, live).Scan(&ext); err != nil || ext != "ext" {
		t.Errorf("live row external id = %q, %v", ext, err)
	}
}

// Archiving a workflow removes its signals: the workflow has ended, so they would never be delivered, and
// each delivered one is already in the action history.
func TestArchiveBatchDropsSignals(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	now := clock.Now()
	id := insertWF(t, db, "FINISHED", "default", now.Add(-40*day), 0)
	keep := insertWF(t, db, "IN_PROGRESS", "default", now, 0)
	for _, wfID := range []int64{id, keep} {
		if _, err := db.Exec(`INSERT INTO workflow_signal (workflow_id, name, created) VALUES (?, 's', ?)`, wfID, now); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.ArchiveBatch("default", now.Add(-30*day), 10); err != nil || n != 1 {
		t.Fatalf("ArchiveBatch = %d, %v; want 1", n, err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_signal WHERE workflow_id = ?`, id); c != 0 {
		t.Errorf("signals of the archived workflow = %d, want 0", c)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow_signal WHERE workflow_id = ?`, keep); c != 1 {
		t.Errorf("signals of the live workflow = %d, want 1", c)
	}
}
