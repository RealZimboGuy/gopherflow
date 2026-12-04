package web

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// archiveWorkflow finishes the workflow and moves it (with its actions) to the archive tables.
func (tw *testWeb) archiveWorkflow(t *testing.T, id int64) {
	t.Helper()
	if tw.Ctrl.manager.ArchiveRepo == nil {
		tw.Ctrl.manager.ArchiveRepo = repository.NewArchiveRepository(tw.DB, core.NewRealClock())
	}
	if _, err := tw.DB.Exec(`UPDATE workflow SET status = 'FINISHED' WHERE id = ?`, id); err != nil {
		t.Fatalf("finish workflow: %v", err)
	}
	n, err := tw.Ctrl.manager.ArchiveRepo.ArchiveBatch("default", time.Now().Add(time.Hour), 100)
	if err != nil || n == 0 {
		t.Fatalf("archive batch: n=%d err=%v", n, err)
	}
}

func (tw *testWeb) getDetails(id int64) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/details/"+strconv.FormatInt(id, 10), nil)
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	req = withRole(req, domain.RoleAdmin)
	w := httptest.NewRecorder()
	tw.Ctrl.workflowDetailsHandler(w, req)
	return w
}

func TestSearchResultsArchivedFlag(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedWorkflow(t, "ext-live")
	id := tw.seedWorkflow(t, "ext-old")
	tw.archiveWorkflow(t, id)

	get := func(query string) string {
		req := httptest.NewRequest(http.MethodGet, "/search/results?"+query, nil)
		w := httptest.NewRecorder()
		tw.Ctrl.searchResultsHandler(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}

	body := get("archived=1")
	if !strings.Contains(body, "ext-old") || strings.Contains(body, "ext-live") {
		t.Errorf("archived search should return only archived rows: %s", body)
	}
	if !strings.Contains(body, `data-archived-badge`) {
		t.Errorf("archived row missing badge")
	}
	id2 := tw.seedWorkflow(t, "ext-old-2")
	tw.archiveWorkflow(t, id2)
	if paged := get("archived=1&limit=1"); !strings.Contains(paged, "archived=1") {
		t.Errorf("paging links must preserve archived=1")
	}

	body = get("")
	if !strings.Contains(body, "ext-live") || strings.Contains(body, "ext-old") {
		t.Errorf("live search should return only live rows")
	}
	if strings.Contains(body, `data-archived-badge`) || strings.Contains(body, "archived=1") {
		t.Errorf("live search must not show badge or archived paging")
	}
}

func TestSearchFormHasArchivedCheckbox(t *testing.T) {
	tw := newTestWeb(t)
	req := httptest.NewRequest(http.MethodGet, "/search", nil)
	w := httptest.NewRecorder()
	tw.Ctrl.searchPageHandler(w, req)
	body := w.Body.String()
	for _, want := range []string{`id="archived"`, `name="archived"`, `value="1"`, "Search archived", `hx-trigger="change"`} {
		if !strings.Contains(body, want) {
			t.Errorf("search page missing %q", want)
		}
	}
	if !strings.Contains(body, `hx-include="#q,#status,#state,#workflowType,#executorGroup,#priority,#archived,#limit,#offset"`) {
		t.Errorf("filters must include #archived")
	}
	if strings.Contains(body, "#executorGroup,#limit") {
		t.Errorf("some hx-include lists still lack #archived")
	}
}

func TestDetailsArchivedIsReadOnly(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-archived")
	if _, err := tw.Actions.Save(&domain.WorkflowAction{WorkflowID: id, Type: "INFO", Name: "arch-action", Text: "hello"}); err != nil {
		t.Fatalf("seed action: %v", err)
	}
	tw.archiveWorkflow(t, id)

	w := tw.getDetails(id)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{"Archived on ", "read only", "ext-archived", "arch-action",
		`id="restoreForm"`, `action="/details/` + strconv.FormatInt(id, 10) + `/restore"`, "Restore to active", "confirm("} {
		if !strings.Contains(body, want) {
			t.Errorf("archived details missing %q", want)
		}
	}
	for _, bad := range []string{`id="updateStateForm"`, `id="updateVarForm"`, `id="tab-btn-updatevar"`,
		`id="tab-updatevar"`, `id="confirmModal"`, `updateStateScriptMount`, `/api/workflows/`} {
		if strings.Contains(body, bad) {
			t.Errorf("archived details must not contain %q", bad)
		}
	}
}

func TestDetailsLiveUnchanged(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-livedetails")
	tw.Ctrl.manager.ArchiveRepo = repository.NewArchiveRepository(tw.DB, core.NewRealClock())

	body := tw.getDetails(id).Body.String()
	for _, want := range []string{`id="updateStateForm"`, `id="updateVarForm"`, `id="tab-btn-updatevar"`, `id="confirmModal"`} {
		if !strings.Contains(body, want) {
			t.Errorf("live details missing %q", want)
		}
	}
	for _, bad := range []string{"read only", `id="restoreForm"`, "Restore to active", "Archived on "} {
		if strings.Contains(body, bad) {
			t.Errorf("live details must not contain %q", bad)
		}
	}
}

func TestDetailsUnknownIs404(t *testing.T) {
	tw := newTestWeb(t)
	tw.Ctrl.manager.ArchiveRepo = repository.NewArchiveRepository(tw.DB, core.NewRealClock())
	if w := tw.getDetails(4242); w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

func TestDetailsListsArchivedChildren(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	parent := tw.seedWorkflow(t, "ext-parent")
	child, err := tw.Workflow.Save(&domain.Workflow{
		Status: "NEW", ExecutorGroup: "default", WorkflowType: "DemoWorkflow", ExternalID: "ext-child",
		BusinessKey: "bk-child", State: "Init", ParentWorkflowID: sql.NullInt64{Int64: parent, Valid: true},
		NextActivation: sql.NullTime{Time: time.Now().UTC(), Valid: true},
	})
	if err != nil {
		t.Fatalf("seed child: %v", err)
	}
	if _, err := tw.DB.Exec(`UPDATE workflow SET status = 'FINISHED' WHERE id = ?`, child); err != nil {
		t.Fatalf("finish child: %v", err)
	}
	// both finished: one batch archives the leaf (child) and leaves the parent live
	tw.archiveWorkflow(t, parent)
	if _, err := tw.Workflow.FindByID(parent); err != nil {
		t.Fatalf("parent should still be live: %v", err)
	}

	body := tw.getDetails(parent).Body.String()
	if !strings.Contains(body, `href="/details/`+strconv.FormatInt(child, 10)+`"`) {
		t.Errorf("archived child not linked")
	}
	if !strings.Contains(body, `data-archived-child`) {
		t.Errorf("archived child not marked Archived")
	}
}

func postRestore(tw *testWeb, id int64, htmx bool) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/details/"+strconv.FormatInt(id, 10)+"/restore", nil)
	req.SetPathValue("id", strconv.FormatInt(id, 10))
	req = req.WithContext(context.WithValue(req.Context(), core.CtxKeyUsername, "alice"))
	req = withRole(req, domain.RoleAdmin)
	if htmx {
		req.Header.Set("HX-Request", "true")
	}
	w := httptest.NewRecorder()
	tw.Ctrl.restoreHandler(w, req)
	return w
}

func TestRestoreHandlerRedirects(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-restore")
	tw.archiveWorkflow(t, id)

	w := postRestore(tw, id, false)
	want := "/details/" + strconv.FormatInt(id, 10)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
		t.Fatalf("got %d %q, want 303 %q", w.Code, w.Header().Get("Location"), want)
	}
	if _, err := tw.Workflow.FindByID(id); err != nil {
		t.Errorf("workflow not live after restore: %v", err)
	}
	var user string
	if err := tw.DB.QueryRow(`SELECT text FROM workflow_actions WHERE workflow_id = ? AND type = 'RESTORED'`, id).Scan(&user); err != nil || !strings.Contains(user, "alice") {
		t.Errorf("restore audit action missing username: %q err=%v", user, err)
	}

	// restoring again: no longer archived
	if w := postRestore(tw, id, false); w.Code != http.StatusNotFound {
		t.Errorf("second restore status = %d, want 404", w.Code)
	}
}

func TestRestoreHandlerHtmxRedirect(t *testing.T) {
	tw := newTestWeb(t)
	id := tw.seedWorkflow(t, "ext-restore-htmx")
	tw.archiveWorkflow(t, id)
	w := postRestore(tw, id, true)
	if got := w.Header().Get("HX-Redirect"); got != "/details/"+strconv.FormatInt(id, 10) {
		t.Errorf("HX-Redirect = %q (status %d)", got, w.Code)
	}
}

func TestRestoreHandlerConflictShowsMessage(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	old := tw.seedWorkflow(t, "ext-dup")
	tw.archiveWorkflow(t, old)
	live := tw.seedWorkflow(t, "ext-dup") // a live workflow now owns the external id

	w := postRestore(tw, old, false)
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "in use by live workflow "+strconv.FormatInt(live, 10)) {
		t.Errorf("conflict message missing: %s", body)
	}
	if !strings.Contains(body, `id="restoreForm"`) || !strings.Contains(body, "read only") {
		t.Errorf("details page not re-rendered in archived view")
	}
}

type failingWorkflowRepo struct {
	engine.WorkflowRepo
	err error
}

func (f failingWorkflowRepo) FindByID(int64) (*domain.Workflow, error) { return nil, f.err }

type fakeArchiveRepo struct {
	engine.ArchiveRepo
	wf  *domain.Workflow
	err error
}

func (f fakeArchiveRepo) FindArchivedByID(int64) (*domain.Workflow, error) { return f.wf, f.err }
func (f fakeArchiveRepo) FindArchivedActions(int64) (*[]domain.WorkflowAction, error) {
	return &[]domain.WorkflowAction{}, nil
}
func (f fakeArchiveRepo) FindArchivedChildren(int64) (*[]domain.Workflow, error) {
	return &[]domain.Workflow{}, nil
}

func TestDetailsLookupErrors(t *testing.T) {
	archivedRow := &domain.Workflow{ID: 7, WorkflowType: "DemoWorkflow", Archived: sql.NullTime{Time: time.Now(), Valid: true}}
	boom := errors.New("connection refused")

	t.Run("live db error is 500 and never archived", func(t *testing.T) {
		tw := newTestWeb(t)
		tw.Ctrl.manager.WorkflowRepo = failingWorkflowRepo{WorkflowRepo: tw.Ctrl.manager.WorkflowRepo, err: boom}
		tw.Ctrl.manager.ArchiveRepo = fakeArchiveRepo{wf: archivedRow}
		w := tw.getDetails(7)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", w.Code)
		}
		if strings.Contains(w.Body.String(), "read only") || strings.Contains(w.Body.String(), "Restore") {
			t.Errorf("must not render archived view: %s", w.Body.String())
		}
	})
	t.Run("archive db error is 500", func(t *testing.T) {
		tw := newTestWeb(t)
		tw.Ctrl.manager.ArchiveRepo = fakeArchiveRepo{err: boom}
		if w := tw.getDetails(7); w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500", w.Code)
		}
	})
	t.Run("not in either is 404", func(t *testing.T) {
		tw := newTestWeb(t)
		tw.Ctrl.manager.ArchiveRepo = fakeArchiveRepo{err: sql.ErrNoRows}
		if w := tw.getDetails(7); w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	})
}

func TestRestoreWakeupWithHandBuiltManager(t *testing.T) {
	// a manager built by hand has a nil wakeup channel; Wakeup must not panic or block
	(&engine.WorkflowManager{}).Wakeup()
}
