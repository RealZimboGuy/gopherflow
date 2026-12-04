package web

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func (tw *testWeb) makeLow(t *testing.T, id int64) {
	t.Helper()
	if _, err := tw.DB.Exec(`UPDATE workflow SET priority = 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
}

func TestSearchFiltersAndBadgesLowPriority(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedWorkflow(t, "ext-normal")
	tw.makeLow(t, tw.seedWorkflow(t, "ext-low"))
	tw.makeLow(t, tw.seedWorkflow(t, "ext-low-2"))

	get := func(query string) string {
		w := httptest.NewRecorder()
		tw.Ctrl.searchResultsHandler(w, httptest.NewRequest(http.MethodGet, "/search/results?"+query, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := get("priority=low")
	if !strings.Contains(body, "ext-low") || strings.Contains(body, "ext-normal") {
		t.Errorf("priority=low should return only low rows: %s", body)
	}
	if !strings.Contains(body, "data-low-badge") {
		t.Error("low row missing its badge")
	}
	if paged := get("priority=low&limit=1"); !strings.Contains(paged, "priority=low") {
		t.Error("paging links must preserve priority=low")
	}
	if body := get("priority=normal"); strings.Contains(body, "ext-low") || strings.Contains(body, "data-low-badge") {
		t.Errorf("priority=normal returned low rows")
	}
}

func TestSearchFormHasPriorityFilter(t *testing.T) {
	tw := newTestWeb(t)
	w := httptest.NewRecorder()
	tw.Ctrl.searchPageHandler(w, httptest.NewRequest(http.MethodGet, "/search", nil))
	body := w.Body.String()
	if !strings.Contains(body, `id="priority"`) || !strings.Contains(body, `<option value="low">`) {
		t.Error("search page lacks the priority filter")
	}
	if strings.Count(body, "#priority") < 5 {
		t.Errorf("every filter must include #priority; found %d", strings.Count(body, "#priority"))
	}
}

func TestDetailsShowsPriority(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-d-low")
	tw.makeLow(t, id)
	if body := tw.getDetails(id).Body.String(); !strings.Contains(body, "data-priority") || !strings.Contains(body, ">low<") {
		t.Errorf("details page does not show priority low")
	}
}

func TestCreatePageOffersPriority(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	req := httptest.NewRequest(http.MethodGet, "/definitions/DemoWorkflow/create", nil)
	req.SetPathValue("name", "DemoWorkflow")
	w := httptest.NewRecorder()
	tw.Ctrl.createWorkflowPageHandler(w, req)
	body := w.Body.String()
	if !strings.Contains(body, `id="priority"`) || !strings.Contains(body, "payload.priority") {
		t.Error("create page does not offer or send priority")
	}
}

func TestBuildVMLowWaiting(t *testing.T) {
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow})
	if vm.LowWaitingCount != 0 {
		t.Fatalf("low waiting = %d, want 0", vm.LowWaitingCount)
	}
	vm = buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, LowWaitingCount: 12,
		LowWaitingOldest: sql.NullTime{Time: vmNow.Add(-90 * time.Second), Valid: true}})
	if vm.LowWaitingText != strconv.Itoa(12) || vm.LowWaitingOldest == "" {
		t.Errorf("vm = %q oldest %q; want 12 and an age", vm.LowWaitingText, vm.LowWaitingOldest)
	}
}
