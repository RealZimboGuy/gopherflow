package controllers

import (
	"database/sql"
	"errors"
	"time"

	"context"
	"encoding/json"
	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

func getWorkflow(t *testing.T, rc *realController, id int64) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/workflows/"+itoa(id), nil)
	req.SetPathValue("id", itoa(id))
	w := httptest.NewRecorder()
	rc.Ctrl.handleGetWorkflowById(w, req)
	return w
}

func TestGetWorkflowByIdFallsBackToArchive(t *testing.T) {
	rc := newRealController(t)
	live := rc.seedWorkflow(t, "ext-live")
	archivedID := rc.seedArchivedWorkflow(t, "ext-arch")

	w := getWorkflow(t, rc, archivedID)
	if w.Code != http.StatusOK {
		t.Fatalf("archived status = %d; body %s", w.Code, w.Body.String())
	}
	var got models.WorkflowApiResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Archived || got.ArchivedAt == nil || got.ExternalID != "ext-arch" {
		t.Errorf("got %+v, want archived workflow with archivedAt", got)
	}

	w = getWorkflow(t, rc, live)
	if w.Code != http.StatusOK {
		t.Fatalf("live status = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), `"archived":false`) || strings.Contains(w.Body.String(), "archivedAt") {
		t.Errorf("live body = %s, want archived:false and no archivedAt", w.Body.String())
	}

	if w = getWorkflow(t, rc, 99999); w.Code != http.StatusNotFound {
		t.Errorf("missing status = %d, want 404", w.Code)
	}
}

func TestGetActionsFallsBackToArchive(t *testing.T) {
	rc := newRealController(t)
	archivedID := rc.seedArchivedWorkflow(t, "ext-arch-actions")
	ac := NewActionsController(rc.Workflow, rc.Actions, rc.Users)
	ac.ArchiveRepo = rc.Archive

	req := httptest.NewRequest(http.MethodGet, "/api/actions/byWorkflowId/x", nil)
	req.SetPathValue("id", itoa(archivedID))
	w := httptest.NewRecorder()
	ac.handleGetActionsForWorkflow(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", w.Code, w.Body.String())
	}
	var got []domain.WorkflowAction
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Text != "archived-entry" {
		t.Errorf("actions = %+v, want the archived action", got)
	}
}

func TestSearchWorkflowsPassesArchivedThrough(t *testing.T) {
	rc := newRealController(t)
	rc.seedWorkflow(t, "ext-live-s")
	rc.seedArchivedWorkflow(t, "ext-arch-s")

	search := func(archived bool) models.SearchWorkflowResponse {
		w := httptest.NewRecorder()
		rc.Ctrl.handleSearchWorkflows(w, postJSON(t, "/api/workflows/search", map[string]any{"archived": archived, "limit": 10}))
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d; body %s", w.Code, w.Body.String())
		}
		var got models.SearchWorkflowResponse
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := search(true); len(got.Workflows) != 1 || got.Workflows[0].ExternalID != "ext-arch-s" {
		t.Errorf("archived search = %+v, want only the archived workflow", got.Workflows)
	}
	if got := search(false); len(got.Workflows) != 1 || got.Workflows[0].ExternalID != "ext-live-s" {
		t.Errorf("live search = %+v, want only the live workflow", got.Workflows)
	}
}

func restore(rc *realController, id int64, user string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/"+itoa(id)+"/restore", nil)
	req.SetPathValue("id", itoa(id))
	if user != "" {
		req = req.WithContext(context.WithValue(req.Context(), core.CtxKeyUsername, user))
	}
	w := httptest.NewRecorder()
	rc.Ctrl.handleRestoreWorkflow(w, req)
	return w
}

func TestRestoreWorkflow(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedArchivedWorkflow(t, "ext-restore")

	w := restore(rc, id, "alice")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", w.Code, w.Body.String())
	}
	var got models.WorkflowApiResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != id || got.Archived || got.ArchivedAt != nil {
		t.Errorf("got %+v, want live restored workflow", got)
	}
	if _, err := rc.Workflow.FindByID(id); err != nil {
		t.Errorf("workflow not live after restore: %v", err)
	}

	// restoring again: no longer archived
	if w = restore(rc, id, "alice"); w.Code != http.StatusNotFound {
		t.Errorf("second restore status = %d, want 404", w.Code)
	}
}

func TestRestoreWorkflowDefaultsUsernameAndRejectsBadInput(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedArchivedWorkflow(t, "ext-restore-anon")
	if w := restore(rc, id, ""); w.Code != http.StatusOK {
		t.Fatalf("status = %d; body %s", w.Code, w.Body.String())
	}
	var text string
	if err := rc.DB.QueryRow(`SELECT text FROM workflow_actions WHERE workflow_id = ? AND text LIKE '%unknown%'`, id).Scan(&text); err != nil {
		t.Errorf("expected an audit action mentioning username unknown: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/workflows/abc/restore", nil)
	req.SetPathValue("id", "abc")
	w := httptest.NewRecorder()
	rc.Ctrl.handleRestoreWorkflow(w, req)
	if w.Code != http.StatusBadRequest {
		t.Errorf("bad id status = %d, want 400", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/workflows/1/restore", nil)
	w = httptest.NewRecorder()
	rc.Ctrl.handleRestoreWorkflow(w, req)
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("wrong method status = %d, want 405", w.Code)
	}
}

func TestRestoreWorkflowConflictOnLiveExternalID(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedArchivedWorkflow(t, "ext-dup")
	rc.seedWorkflow(t, "ext-dup") // a live workflow now owns the external id

	w := restore(rc, id, "alice")
	if w.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409; body %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "ext-dup") {
		t.Errorf("body %q should name the external id", w.Body.String())
	}
}

func TestRestoreWorkflowNotFound(t *testing.T) {
	rc := newRealController(t)
	if w := restore(rc, 424242, "alice"); w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

func TestUpdateStateOnArchivedWorkflowNotFound(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedArchivedWorkflow(t, "ext-arch-mut")

	req := postJSON(t, "/api/workflows/"+itoa(id)+"/state", map[string]any{"state": "Review"})
	req.SetPathValue("id", itoa(id))
	w := httptest.NewRecorder()
	rc.Ctrl.handleUpdateWorkflowState(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

// fakeArchive overrides only the archive reads/restore the handlers use; other methods panic via the nil embed.
type fakeArchive struct {
	engine.ArchiveRepo
	wf         *domain.Workflow
	wfErr      error
	actions    *[]domain.WorkflowAction
	actionsErr error
	restoreErr error
	calls      int
}

func (f *fakeArchive) FindArchivedByID(id int64) (*domain.Workflow, error) {
	f.calls++
	return f.wf, f.wfErr
}
func (f *fakeArchive) FindArchivedActions(id int64) (*[]domain.WorkflowAction, error) {
	f.calls++
	return f.actions, f.actionsErr
}
func (f *fakeArchive) Restore(id int64, username string) error { return f.restoreErr }

var errBoom = errors.New("boom")

func fakeManager(wfRepo engine.WorkflowRepo, arch engine.ArchiveRepo) *engine.WorkflowManager {
	return &engine.WorkflowManager{WorkflowRepo: wfRepo, ArchiveRepo: arch}
}

func TestGetWorkflowLiveLookupErrorIs500(t *testing.T) {
	arch := &fakeArchive{wf: &domain.Workflow{ID: 5, Archived: sql.NullTime{Time: time.Now(), Valid: true}}}
	c := &WorkflowsController{WorkflowManager: fakeManager(
		&MockWorkflowRepo{FindByIDFunc: func(int64) (*domain.Workflow, error) { return nil, errBoom }}, arch)}
	req := httptest.NewRequest(http.MethodGet, "/api/workflows/5", nil)
	req.SetPathValue("id", "5")
	w := httptest.NewRecorder()
	c.handleGetWorkflowById(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if strings.Contains(w.Body.String(), "archived") || arch.calls != 0 {
		t.Errorf("must not consult or report the archive; body %s calls %d", w.Body.String(), arch.calls)
	}
}

func TestGetWorkflowArchiveLookupErrorIs500(t *testing.T) {
	arch := &fakeArchive{wfErr: errBoom}
	c := &WorkflowsController{WorkflowManager: fakeManager(
		&MockWorkflowRepo{FindByIDFunc: func(int64) (*domain.Workflow, error) { return nil, sql.ErrNoRows }}, arch)}
	req := httptest.NewRequest(http.MethodGet, "/api/workflows/5", nil)
	req.SetPathValue("id", "5")
	w := httptest.NewRecorder()
	c.handleGetWorkflowById(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want 500", w.Code)
	}
}

func TestGetActionsLiveWorkflowDoesNotTouchArchive(t *testing.T) {
	arch := &fakeArchive{}
	ac := NewActionsController(&MockWorkflowRepo{}, &MockWorkflowActionRepo{
		FindAllByWorkflowIDFunc: func(id int64) (*[]domain.WorkflowAction, error) {
			return &[]domain.WorkflowAction{{ID: 1, WorkflowID: id}}, nil
		}}, &MockUserRepo{})
	ac.ArchiveRepo = arch
	req := httptest.NewRequest(http.MethodGet, "/api/actions/byWorkflowId/7", nil)
	req.SetPathValue("id", "7")
	w := httptest.NewRecorder()
	ac.handleGetActionsForWorkflow(w, req)
	if w.Code != http.StatusOK || arch.calls != 0 {
		t.Errorf("status %d archive calls %d, want 200 and 0", w.Code, arch.calls)
	}
}

func TestGetActionsArchivedWorkflowWithNoActionsIsEmptyList(t *testing.T) {
	arch := &fakeArchive{actions: &[]domain.WorkflowAction{}}
	ac := NewActionsController(
		&MockWorkflowRepo{FindByIDFunc: func(int64) (*domain.Workflow, error) { return nil, sql.ErrNoRows }},
		&MockWorkflowActionRepo{FindAllByWorkflowIDFunc: func(int64) (*[]domain.WorkflowAction, error) {
			return &[]domain.WorkflowAction{}, nil
		}}, &MockUserRepo{})
	ac.ArchiveRepo = arch
	req := httptest.NewRequest(http.MethodGet, "/api/actions/byWorkflowId/7", nil)
	req.SetPathValue("id", "7")
	w := httptest.NewRecorder()
	ac.handleGetActionsForWorkflow(w, req)
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("status %d body %q, want 200 and []", w.Code, w.Body.String())
	}
}

func TestGetActionsErrorsAre500(t *testing.T) {
	noRows := &MockWorkflowRepo{FindByIDFunc: func(int64) (*domain.Workflow, error) { return nil, sql.ErrNoRows }}
	dbErr := &MockWorkflowRepo{FindByIDFunc: func(int64) (*domain.Workflow, error) { return nil, errBoom }}
	empty := &MockWorkflowActionRepo{FindAllByWorkflowIDFunc: func(int64) (*[]domain.WorkflowAction, error) {
		return &[]domain.WorkflowAction{}, nil
	}}
	for name, tc := range map[string]struct {
		wf   *MockWorkflowRepo
		arch *fakeArchive
	}{
		"live lookup error":    {dbErr, &fakeArchive{actions: &[]domain.WorkflowAction{{ID: 1}}}},
		"archive lookup error": {noRows, &fakeArchive{actionsErr: errBoom}},
	} {
		ac := NewActionsController(tc.wf, empty, &MockUserRepo{})
		ac.ArchiveRepo = tc.arch
		req := httptest.NewRequest(http.MethodGet, "/api/actions/byWorkflowId/7", nil)
		req.SetPathValue("id", "7")
		w := httptest.NewRecorder()
		ac.handleGetActionsForWorkflow(w, req)
		if w.Code != http.StatusInternalServerError {
			t.Errorf("%s: status = %d, want 500", name, w.Code)
		}
	}
}

func TestRestoreNilArchiveRepoIs404(t *testing.T) {
	c := &WorkflowsController{WorkflowManager: fakeManager(&MockWorkflowRepo{}, nil)}
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/5/restore", nil)
	req.SetPathValue("id", "5")
	w := httptest.NewRecorder()
	c.handleRestoreWorkflow(w, req)
	if w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}

func TestRestoreCommittedButReloadFailsStill200(t *testing.T) {
	c := &WorkflowsController{WorkflowManager: fakeManager(
		&MockWorkflowRepo{FindByIDFunc: func(int64) (*domain.Workflow, error) { return nil, errBoom }}, &fakeArchive{})}
	req := httptest.NewRequest(http.MethodPost, "/api/workflows/5/restore", nil)
	req.SetPathValue("id", "5")
	w := httptest.NewRecorder()
	c.handleRestoreWorkflow(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body %s", w.Code, w.Body.String())
	}
	var got models.WorkflowApiResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.ID != 5 || got.Archived {
		t.Errorf("body %s err %v, want id 5 archived false", w.Body.String(), err)
	}
}

// GET /api/workflowByExternalId falls back to the archive, as the by-id endpoint does.
func TestGetByExternalIDFallsBackToArchive(t *testing.T) {
	rc := newRealController(t)
	id := rc.seedArchivedWorkflow(t, "ext-archived")
	req := httptest.NewRequest(http.MethodGet, "/api/workflowByExternalId/ext-archived", nil)
	req.SetPathValue("externalId", "ext-archived")
	rr := httptest.NewRecorder()
	rc.Ctrl.handleGetWorkflowByExternalId(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.String())
	}
	var got models.WorkflowApiResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil || got.ID != id || !got.Archived {
		t.Fatalf("body = %s, want archived workflow %d", rr.Body.String(), id)
	}
}
