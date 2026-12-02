package web

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

func getExecutorsLive(t *testing.T, tw *testWeb) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/executors/live", nil)
	w := httptest.NewRecorder()
	tw.Ctrl.executorsLiveHandler(w, req)
	return w
}

func TestExecutorsPageShell(t *testing.T) {
	tw := newTestWeb(t)
	req := httptest.NewRequest(http.MethodGet, "/executors", nil)
	w := httptest.NewRecorder()

	tw.Ctrl.executorsHandler(w, req)

	assertRendered(t, w, `hx-get="/executors/live"`, "every 15s")
}

func TestExecutorsLiveEmpty(t *testing.T) {
	tw := newTestWeb(t)
	assertRendered(t, getExecutorsLive(t, tw), "No live executors")
}

func TestExecutorsLiveShowsNode(t *testing.T) {
	tw := newTestWeb(t)
	now := time.Now().UTC()
	id, err := tw.Execs.Save(&domain.Executor{Name: "node-a", Group: "reports", WorkerCount: 15, QueueCapacity: 15, Started: now.Add(-time.Hour)})
	if err != nil {
		t.Fatalf("seed executor: %v", err)
	}
	if err := tw.Execs.UpdateHeartbeat(id, now, 9, 2); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	stats := repository.NewExecutorStatsRepository(tw.DB, core.NewRealClock())
	if err := stats.Save(&domain.ExecutorStat{ExecutorID: id, Bucket: now.Add(-2 * time.Minute).Truncate(time.Minute), RunsFinished: 10, Errors: 1}); err != nil {
		t.Fatalf("seed stats: %v", err)
	}
	wfID, err := tw.Workflow.Save(&domain.Workflow{
		Status: "EXECUTING", ExecutorGroup: "reports", WorkflowType: "DemoWorkflow",
		ExternalID: "ext-live", BusinessKey: "bk", State: "Init",
		ExecutorID: sql.NullString{String: strconv.FormatInt(id, 10), Valid: true},
	})
	if err != nil {
		t.Fatalf("seed workflow: %v", err)
	}

	assertRendered(t, getExecutorsLive(t, tw),
		"node-a", "reports", "9</b> / 15 busy", "at last heartbeat · peak 9 in last 2 min",
		"<title>10 runs, 1 errors</title>", "</b>/min (5 min avg)", `href="/details/`+strconv.FormatInt(wfID, 10)+`"`)
}

func TestExecutorsLiveStoppedCollapsed(t *testing.T) {
	tw := newTestWeb(t)
	then := time.Now().UTC().Add(-3 * time.Hour)
	if _, err := tw.Execs.Save(&domain.Executor{Name: "old-node", Started: then.Add(-time.Hour), LastActive: then}); err != nil {
		t.Fatalf("seed executor: %v", err)
	}

	w := getExecutorsLive(t, tw)
	assertRendered(t, w, "1 stopped executor", "old-node")
	body := w.Body.String()
	d := strings.Index(body, "<details")
	m := strings.Index(body, "1 stopped executor")
	if d < 0 || m < d {
		t.Errorf("stopped summary should sit inside a <details> element")
	}
	if strings.Contains(body, "1 stopped executors") {
		t.Errorf("singular count must not be pluralised")
	}
}

func TestExecutorsLiveEscapesName(t *testing.T) {
	tw := newTestWeb(t)
	if _, err := tw.Execs.Save(&domain.Executor{Name: "<script>x</script>", LastActive: time.Now().UTC()}); err != nil {
		t.Fatalf("seed executor: %v", err)
	}

	w := getExecutorsLive(t, tw)
	assertRendered(t, w, "&lt;script&gt;")
	if strings.Contains(w.Body.String(), "<script>x</script>") {
		t.Errorf("executor name was not escaped")
	}
}

func TestExecutorsLiveClampsBusyBar(t *testing.T) {
	tw := newTestWeb(t)
	now := time.Now().UTC()
	id, err := tw.Execs.Save(&domain.Executor{Name: "over", WorkerCount: 2, QueueCapacity: 2, LastActive: now})
	if err != nil {
		t.Fatalf("seed executor: %v", err)
	}
	if err := tw.Execs.UpdateHeartbeat(id, now, 5, 0); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	w := getExecutorsLive(t, tw)
	assertRendered(t, w, "width:100%")
	if strings.Contains(w.Body.String(), "width:250%") {
		t.Errorf("busy bar width was not clamped")
	}
}

func TestSettingsShowsStatsKeys(t *testing.T) {
	tw := newTestWeb(t)
	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	w := httptest.NewRecorder()

	tw.Ctrl.settingsHandler(w, req)

	assertRendered(t, w, "GFLOW_ENGINE_STATS_RETENTION_DAYS", "GFLOW_ENGINE_STATS_FLUSH_INTERVAL")
}
