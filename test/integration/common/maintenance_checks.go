package common

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/internal/maintenance"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// repoGroup is an executor group no engine serves, so repository-level checks
// are never touched by the running engine or its maintenance workflow.
const repoGroup = "maintenance-check-nobody"

// RunMaintenanceChecks runs the maintenance and archive checks against a
// started app. baseURL is like http://localhost:9019. The registry must
// contain QuickWorkflow and the engine must serve the "default" group.
func RunMaintenanceChecks(t *testing.T, db *sql.DB, baseURL string) {
	t.Helper()
	m := &maintenanceCheck{t: t, db: db, base: baseURL, client: &http.Client{Timeout: 15 * time.Second}}
	m.clock = core.NewRealClock()
	m.workflows = repository.NewWorkflowRepository(db, m.clock)
	m.archive = repository.NewArchiveRepository(db, m.clock)
	m.actions = repository.NewWorkflowActionRepository(db, m.clock)

	m.waitForMaintenanceInstance()
	archivedID := m.archiveEndToEnd()
	m.readArchive(archivedID)
	m.restoreRoundTrip(archivedID)
	m.repositoryChecks()
	m.restoreRefusedOnDuplicateExternalID()
	m.restoreOrphanedChild()
	m.consoleRestore()
}

type maintenanceCheck struct {
	t         *testing.T
	db        *sql.DB
	base      string
	client    *http.Client
	clock     core.Clock
	workflows *repository.WorkflowRepository
	archive   *repository.ArchiveRepository
	actions   *repository.WorkflowActionRepository
	maintID   int64
}

func (m *maintenanceCheck) q(query string) string {
	if config.GetSystemSettingString(config.DATABASE_TYPE) != config.DATABASE_TYPE_POSTGRES {
		return query
	}
	var b strings.Builder
	n := 0
	for _, r := range query {
		if r == '?' {
			n++
			fmt.Fprintf(&b, "$%d", n)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (m *maintenanceCheck) timeArg(ts time.Time) any {
	switch config.GetSystemSettingString(config.DATABASE_TYPE) {
	case config.DATABASE_TYPE_SQLLITE:
		return ts.UTC().Format("2006-01-02 15:04:05.000")
	case config.DATABASE_TYPE_MYSQL:
		return ts.UTC().Format("2006-01-02 15:04:05.000000")
	}
	return ts.UTC()
}

func (m *maintenanceCheck) count(query string, args ...any) int {
	m.t.Helper()
	var n int
	if err := m.db.QueryRow(m.q(query), args...).Scan(&n); err != nil {
		m.t.Fatalf("%s: %v", query, err)
	}
	return n
}

func (m *maintenanceCheck) do(method, path string, body any) (int, []byte) {
	m.t.Helper()
	var rdr *bytes.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		rdr = bytes.NewReader(data)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequest(method, m.base+path, rdr)
	if err != nil {
		m.t.Fatalf("%s %s: %v", method, path, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-API-Key", testAPIKey)
	resp, err := m.client.Do(req)
	if err != nil {
		m.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(resp.Body)
	return resp.StatusCode, buf.Bytes()
}

func (m *maintenanceCheck) getWorkflow(id int64) (int, models.WorkflowApiResponse) {
	m.t.Helper()
	code, body := m.do("GET", fmt.Sprintf("/api/workflows/%d", id), nil)
	var wf models.WorkflowApiResponse
	if code == http.StatusOK {
		if err := json.Unmarshal(body, &wf); err != nil {
			m.t.Fatalf("decode workflow %d: %v: %s", id, err, body)
		}
	}
	return code, wf
}

func (m *maintenanceCheck) search(archived bool, externalID string) []domain.Workflow {
	m.t.Helper()
	code, body := m.do("POST", "/api/workflows/search", models.SearchWorkflowRequest{ExternalID: externalID, Archived: archived, Limit: 50})
	if code != http.StatusOK {
		m.t.Fatalf("search archived=%v: %d %s", archived, code, body)
	}
	var res models.SearchWorkflowResponse
	if err := json.Unmarshal(body, &res); err != nil {
		m.t.Fatalf("decode search: %v: %s", err, body)
	}
	return res.Workflows
}

func (m *maintenanceCheck) createQuick(externalID string) int64 {
	m.t.Helper()
	code, body := m.do("POST", "/api/workflows", models.CreateWorkflowRequest{
		ExternalID: externalID, ExecutorGroup: "default", WorkflowType: "QuickWorkflow",
		BusinessKey: "maintenance-check", StateVars: map[string]string{"ip": "127.0.0.1"},
	})
	if code != http.StatusOK {
		m.t.Fatalf("create workflow: %d %s", code, body)
	}
	var res models.CreateWorkflowResponse
	if err := json.Unmarshal(body, &res); err != nil {
		m.t.Fatalf("decode create: %v", err)
	}
	return res.ID
}

func (m *maintenanceCheck) waitStatus(id int64, status string) {
	m.t.Helper()
	waitFor(m.t, 30*time.Second, fmt.Sprintf("workflow %d to reach %s", id, status), func() bool {
		code, wf := m.getWorkflow(id)
		return code == http.StatusOK && wf.Status == status
	})
}

// 1. a live maintenance instance reaches Maintain.
func (m *maintenanceCheck) waitForMaintenanceInstance() {
	t := m.t
	WaitForExecutors(t, portOf(m.base), 30*time.Second)
	externalID := maintenance.ExternalID("default")
	waitFor(t, 30*time.Second, "the maintenance instance to reach Maintain", func() bool {
		var id int64
		var state string
		err := m.db.QueryRow(m.q(`SELECT id, state FROM workflow WHERE workflow_type = ? AND external_id = ?`),
			maintenance.WorkflowType, externalID).Scan(&id, &state)
		if err != nil {
			return false
		}
		m.maintID = id
		return state == maintenance.StateMaintain
	})
	var status string
	if err := m.db.QueryRow(m.q(`SELECT status FROM workflow WHERE id = ?`), m.maintID).Scan(&status); err != nil {
		t.Fatalf("read maintenance status: %v", err)
	}
	for _, s := range repository.AtRestStatuses {
		if status == s {
			t.Fatalf("maintenance instance %d is at rest (%s), it must stay live", m.maintID, status)
		}
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow WHERE workflow_type = ?`, maintenance.WorkflowType); n != 1 {
		t.Errorf("expected exactly one maintenance instance, got %d", n)
	}
}

// 2. an old finished workflow and its actions are archived by a real run.
func (m *maintenanceCheck) archiveEndToEnd() int64 {
	t := m.t
	id := m.createQuick("maintenance-check-archive")
	m.waitStatus(id, "FINISHED")
	if n := m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, id); n == 0 {
		t.Fatalf("workflow %d has no actions to archive", id)
	}
	actionsBefore := m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, id)

	old := time.Now().Add(-40 * 24 * time.Hour)
	if _, err := m.db.Exec(m.q(`UPDATE workflow SET modified = ? WHERE id = ?`), m.timeArg(old), id); err != nil {
		t.Fatalf("age workflow: %v", err)
	}
	// a live workflow, equally old, must be left alone
	liveID := m.createLiveOld()

	// the first run is scheduled one interval after Init, so trigger it explicitly
	if err := m.workflows.UpdateNextActivationSpecific(m.maintID, time.Now().Add(-time.Second)); err != nil {
		t.Fatalf("schedule maintenance: %v", err)
	}
	// creating a workflow wakes the engine so it does not wait for the poll
	m.createQuick("maintenance-check-wake")

	waitFor(t, 60*time.Second, "the workflow to be archived", func() bool {
		return m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id) == 1 &&
			m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, id) == 0
	})
	if n := m.count(`SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, id); n != actionsBefore {
		t.Errorf("archived actions = %d, want %d", n, actionsBefore)
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, id); n != 0 {
		t.Errorf("%d actions left in the live table", n)
	}
	waitFor(t, 30*time.Second, "a LOG action containing Archived:", func() bool {
		return m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ? AND type = 'LOG' AND text LIKE '%Archived:%'`, m.maintID) > 0
	})
	if n := m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, liveID); n != 1 {
		t.Errorf("the live old workflow %d left the live table", liveID)
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, liveID); n != 0 {
		t.Errorf("the live old workflow %d was archived", liveID)
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, m.maintID); n != 1 {
		t.Errorf("the maintenance instance is no longer live")
	}
	return id
}

// createLiveOld inserts an IN_PROGRESS workflow in the group the app serves,
// modified 40 days ago, with a far-future next_activation so the engine never
// runs it. Only the status guard keeps maintenance from archiving it.
func (m *maintenanceCheck) createLiveOld() int64 {
	old := time.Now().UTC().Add(-40 * 24 * time.Hour)
	wf := &domain.Workflow{
		Status: "IN_PROGRESS", Created: old, Modified: old,
		NextActivation: sql.NullTime{Time: time.Now().UTC().Add(5 * 365 * 24 * time.Hour), Valid: true},
		ExecutorGroup:  "default",
		WorkflowType:   "QuickWorkflow", ExternalID: "maintenance-check-live-old", State: "Init",
	}
	if _, err := m.workflows.Save(wf); err != nil {
		m.t.Fatalf("save live old workflow: %v", err)
	}
	return wf.ID
}

// 3. the archive is searchable and readable, and read only.
func (m *maintenanceCheck) readArchive(id int64) {
	t := m.t
	const ext = "maintenance-check-archive"
	found := m.search(true, ext)
	if len(found) != 1 || found[0].ID != id {
		t.Errorf("archived search = %+v, want workflow %d", found, id)
	}
	if live := m.search(false, ext); len(live) != 0 {
		t.Errorf("live search returned archived workflow: %+v", live)
	}
	code, wf := m.getWorkflow(id)
	if code != http.StatusOK || !wf.Archived || wf.ArchivedAt == nil || wf.Status != "FINISHED" {
		t.Errorf("GET archived workflow = %d %+v, want 200 archived FINISHED", code, wf)
	}
	code, body := m.do("GET", fmt.Sprintf("/api/actions/byWorkflowId/%d", id), nil)
	if code != http.StatusOK || !strings.Contains(string(body), "Init") {
		t.Errorf("GET archived actions = %d %s", code, body)
	}
	code, body = m.do("POST", fmt.Sprintf("/api/workflows/%d/state", id), models.UpdateWorkflowStateRequest{State: "Init"})
	if code != http.StatusNotFound {
		t.Errorf("state change on archived workflow = %d %s, want 404", code, body)
	}
}

// 4. restore returns the workflow, and new ids stay above every existing id.
func (m *maintenanceCheck) restoreRoundTrip(id int64) {
	t := m.t
	archivedActions := m.count(`SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, id)
	code, body := m.do("POST", fmt.Sprintf("/api/workflows/%d/restore", id), nil)
	if code != http.StatusOK {
		t.Fatalf("restore = %d %s", code, body)
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, id); n != 1 {
		t.Errorf("restored workflow missing from the live table")
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id); n != 0 {
		t.Errorf("restored workflow still in the archive")
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, id); n < archivedActions {
		t.Errorf("restored actions = %d, want at least %d", n, archivedActions)
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, id); n != 0 {
		t.Errorf("%d actions left in the archive", n)
	}
	if n := m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ? AND type = 'RESTORED'`, id); n != 1 {
		t.Errorf("RESTORED actions = %d, want 1", n)
	}
	if code, wf := m.getWorkflow(id); code != http.StatusOK || wf.Archived {
		t.Errorf("GET restored workflow = %d archived=%v", code, wf.Archived)
	}
	if code, _ := m.do("POST", fmt.Sprintf("/api/workflows/%d/restore", id), nil); code != http.StatusNotFound {
		t.Errorf("second restore = %d, want 404", code)
	}

	var maxID int64
	for _, q := range []string{`SELECT COALESCE(MAX(id), 0) FROM workflow`, `SELECT COALESCE(MAX(id), 0) FROM workflow_archive`} {
		var v int64
		if err := m.db.QueryRow(q).Scan(&v); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if v > maxID {
			maxID = v
		}
	}
	newID := m.createQuick("maintenance-check-after-restore")
	if newID <= maxID {
		t.Errorf("new workflow id %d is not above existing max id %d", newID, maxID)
	}
}

// 5. repository level checks directly on the engine's database.
func (m *maintenanceCheck) repositoryChecks() {
	t := m.t
	old := time.Now().UTC().Add(-40 * 24 * time.Hour)
	cutoff := time.Now().UTC().Add(-30 * 24 * time.Hour)
	save := func(status, ext string, parent *int64) int64 {
		wf := &domain.Workflow{
			Status: status, Created: old, Modified: old, ExecutorGroup: repoGroup,
			WorkflowType: "QuickWorkflow", ExternalID: ext, State: "Init",
		}
		if parent != nil {
			wf.ParentWorkflowID = sql.NullInt64{Int64: *parent, Valid: true}
		}
		if _, err := m.workflows.Save(wf); err != nil {
			t.Fatalf("save %s: %v", ext, err)
		}
		return wf.ID
	}
	addActions := func(wfID int64, n int) {
		for i := 0; i < n; i++ {
			if _, err := m.actions.Save(&domain.WorkflowAction{
				WorkflowID: wfID, Type: "LOG", Name: "check", Text: fmt.Sprintf("action %d", i), DateTime: time.Now().UTC(),
			}); err != nil {
				t.Fatalf("save action: %v", err)
			}
		}
	}
	inArchive := func(id int64) bool {
		return m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id) == 1
	}
	inLive := func(id int64) bool {
		return m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, id) == 1
	}

	// parent waits for its child; live workflows are never taken
	parent := save("FINISHED", "repo-parent", nil)
	child := save("FINISHED", "repo-child", &parent)
	running := save("IN_PROGRESS", "repo-running", nil)
	addActions(parent, 2)
	addActions(child, 3)

	n, err := m.archive.ArchiveBatch(repoGroup, cutoff, 100)
	if err != nil {
		t.Fatalf("ArchiveBatch 1: %v", err)
	}
	if n != 1 || !inArchive(child) || !inLive(parent) {
		t.Fatalf("first batch moved %d; child archived=%v parent live=%v, want the child only", n, inArchive(child), inLive(parent))
	}
	if c := m.count(`SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, child); c != 3 {
		t.Errorf("child archived actions = %d, want 3", c)
	}
	if n, err = m.archive.ArchiveBatch(repoGroup, cutoff, 100); err != nil || n != 1 || !inArchive(parent) {
		t.Fatalf("second batch = %d, %v; parent archived=%v", n, err, inArchive(parent))
	}
	if n, err = m.archive.ArchiveBatch(repoGroup, cutoff, 100); err != nil || n != 0 {
		t.Errorf("third batch = %d, %v, want 0", n, err)
	}
	if !inLive(running) {
		t.Errorf("a live workflow was archived")
	}

	// restore the child: its archived parent comes back with it
	if err := m.archive.Restore(child, "maintenance-check"); err != nil {
		t.Fatalf("Restore child: %v", err)
	}
	if !inLive(child) || !inLive(parent) || inArchive(child) || inArchive(parent) {
		t.Errorf("restore of child did not bring child and parent back")
	}
	if c := m.count(`SELECT COUNT(*) FROM workflow_actions WHERE workflow_id = ?`, child); c != 4 {
		t.Errorf("restored child actions = %d, want 3 plus RESTORED", c)
	}
	// the restored rows are fresh, so nothing is archivable yet
	if n, err = m.archive.ArchiveBatch(repoGroup, cutoff, 100); err != nil || n != 0 {
		t.Errorf("batch after restore = %d, %v, want 0", n, err)
	}

	// archive again, then delete from the archive by age
	age := func(ids ...int64) {
		for _, id := range ids {
			if _, err := m.db.Exec(m.q(`UPDATE workflow SET modified = ? WHERE id = ?`), m.timeArg(old), id); err != nil {
				t.Fatalf("age: %v", err)
			}
		}
	}
	age(child, parent)
	for i := 0; i < 2; i++ {
		if n, err = m.archive.ArchiveBatch(repoGroup, cutoff, 100); err != nil || n != 1 {
			t.Fatalf("re-archive batch %d = %d, %v", i, n, err)
		}
	}
	if n, err = m.archive.DeleteArchivedBatch(repoGroup, time.Now().Add(-time.Hour), 100); err != nil || n != 0 {
		t.Errorf("delete with an old cutoff = %d, %v, want 0", n, err)
	}
	if n, err = m.archive.DeleteArchivedBatch(repoGroup, time.Now().Add(time.Hour), 1); err != nil || n != 1 {
		t.Fatalf("delete batch of 1 = %d, %v, want 1", n, err)
	}
	if n, err = m.archive.DeleteArchivedBatch(repoGroup, time.Now().Add(time.Hour), 100); err != nil || n != 1 {
		t.Fatalf("delete remaining = %d, %v, want 1", n, err)
	}
	if inArchive(child) || inArchive(parent) {
		t.Errorf("archive rows survived DeleteArchivedBatch")
	}
	if c := m.count(`SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id IN (?, ?)`, child, parent); c != 0 {
		t.Errorf("%d archived actions survived DeleteArchivedBatch", c)
	}
	if !inLive(running) {
		t.Errorf("a live workflow was deleted")
	}

	// trim: 12 actions, keep the newest 5
	trim := save("IN_PROGRESS", "repo-trim", nil)
	addActions(trim, 12)
	var ids []int64
	rows, err := m.db.Query(m.q(`SELECT id FROM workflow_actions WHERE workflow_id = ? ORDER BY id`), trim)
	if err != nil {
		t.Fatalf("list actions: %v", err)
	}
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	deleted, err := m.archive.TrimActions(repoGroup, 5, 100)
	if err != nil || deleted != 7 {
		t.Fatalf("TrimActions = %d, %v, want 7", deleted, err)
	}
	var kept []int64
	rows, err = m.db.Query(m.q(`SELECT id FROM workflow_actions WHERE workflow_id = ? ORDER BY id`), trim)
	if err != nil {
		t.Fatalf("list kept: %v", err)
	}
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		kept = append(kept, id)
	}
	rows.Close()
	want := ids[7:]
	if len(kept) != 5 {
		t.Fatalf("kept %v, want newest five %v", kept, want)
	}
	for i := range want {
		if kept[i] != want[i] {
			t.Errorf("kept %v, want newest five %v", kept, want)
			break
		}
	}
	if deleted, err = m.archive.TrimActions(repoGroup, 5, 100); err != nil || deleted != 0 {
		t.Errorf("second TrimActions = %d, %v, want 0", deleted, err)
	}
}

// saveArchived saves an old FINISHED workflow with one action in repoGroup and archives it.
func (m *maintenanceCheck) saveArchived(ext string, parent *int64) int64 {
	t := m.t
	old := time.Now().UTC().Add(-40 * 24 * time.Hour)
	wf := &domain.Workflow{
		Status: "FINISHED", Created: old, Modified: old, ExecutorGroup: repoGroup,
		WorkflowType: "QuickWorkflow", ExternalID: ext, State: "Init",
	}
	if parent != nil {
		wf.ParentWorkflowID = sql.NullInt64{Int64: *parent, Valid: true}
	}
	if _, err := m.workflows.Save(wf); err != nil {
		t.Fatalf("save %s: %v", ext, err)
	}
	if _, err := m.actions.Save(&domain.WorkflowAction{WorkflowID: wf.ID, Type: "LOG", Name: "check", Text: "x", DateTime: time.Now().UTC()}); err != nil {
		t.Fatalf("save action: %v", err)
	}
	return wf.ID
}

func (m *maintenanceCheck) archiveOne(id int64) {
	m.t.Helper()
	n, err := m.archive.ArchiveBatch(repoGroup, time.Now().UTC().Add(-30*24*time.Hour), 100)
	if err != nil || n != 1 || m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id) != 1 {
		m.t.Fatalf("archiving %d: moved %d, %v", id, n, err)
	}
}

// restore is refused with 409 when any live workflow (any type or status) has the same external id.
func (m *maintenanceCheck) restoreRefusedOnDuplicateExternalID() {
	t := m.t
	const ext = "repo-duplicate-external-id"
	id := m.saveArchived(ext, nil)
	m.archiveOne(id)
	now := time.Now().UTC()
	live := &domain.Workflow{
		Status: "FINISHED", Created: now, Modified: now, ExecutorGroup: repoGroup,
		WorkflowType: "SomeOtherWorkflow", ExternalID: ext, State: "End",
	}
	if _, err := m.workflows.Save(live); err != nil {
		t.Fatalf("save live duplicate: %v", err)
	}
	code, body := m.do("POST", fmt.Sprintf("/api/workflows/%d/restore", id), nil)
	if code != http.StatusConflict {
		t.Errorf("restore with duplicate external id = %d %s, want 409", code, body)
	}
	if m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id) != 1 || m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, id) != 0 {
		t.Errorf("refused restore changed the tables for workflow %d", id)
	}
	if m.count(`SELECT COUNT(*) FROM workflow_actions_archive WHERE workflow_id = ?`, id) != 1 {
		t.Errorf("refused restore lost the archived action")
	}
}

// a child whose parent exists in neither table restores with a NULL parent link.
func (m *maintenanceCheck) restoreOrphanedChild() {
	t := m.t
	parent := m.saveArchived("repo-orphan-parent", nil)
	child := m.saveArchived("repo-orphan-child", &parent)
	m.archiveOne(child)
	m.archiveOne(parent)
	for _, q := range []string{
		`DELETE FROM workflow_actions_archive WHERE workflow_id = ?`,
		`DELETE FROM workflow_archive WHERE id = ?`,
	} {
		if _, err := m.db.Exec(m.q(q), parent); err != nil {
			t.Fatalf("remove archived parent: %v", err)
		}
	}
	if err := m.archive.Restore(child, "maintenance-check"); err != nil {
		t.Fatalf("Restore orphaned child: %v", err)
	}
	if m.count(`SELECT COUNT(*) FROM workflow WHERE id = ? AND parent_workflow_id IS NULL`, child) != 1 {
		t.Errorf("restored child %d should be live with a NULL parent_workflow_id", child)
	}
	if m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, parent) != 0 {
		t.Errorf("the missing parent appeared in the live table")
	}
}

// the console restore route redirects and the workflow is live again.
func (m *maintenanceCheck) consoleRestore() {
	t := m.t
	id := m.saveArchived("repo-console-restore", nil)
	m.archiveOne(id)
	client := &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, _ := http.NewRequest("POST", fmt.Sprintf("%s/details/%d/restore", m.base, id), nil)
	req.Header.Set("X-API-Key", testAPIKey)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST /details/%d/restore: %v", id, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != fmt.Sprintf("/details/%d", id) {
		t.Errorf("console restore = %d Location %q, want 303 /details/%d", resp.StatusCode, resp.Header.Get("Location"), id)
	}
	if m.count(`SELECT COUNT(*) FROM workflow WHERE id = ?`, id) != 1 || m.count(`SELECT COUNT(*) FROM workflow_archive WHERE id = ?`, id) != 0 {
		t.Errorf("workflow %d is not live after the console restore", id)
	}
}

func portOf(base string) int {
	var p int
	i := strings.LastIndex(base, ":")
	fmt.Sscanf(base[i+1:], "%d", &p)
	return p
}
