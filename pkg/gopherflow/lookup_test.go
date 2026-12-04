package gopherflow

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// newLookupApp sets up an app on a fresh SQLite file without running the engine, so workflows stay NEW.
func newLookupApp(t *testing.T) *App {
	t.Helper()
	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "lookup.db"))
	t.Setenv(config.MAINTENANCE_ENABLED, "false")
	prevMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = prevMux })
	app := Setup(map[string]func() core.Workflow{"StartTest": func() core.Workflow { return &startTestWorkflow{} }})
	t.Cleanup(func() { _ = app.DB.Close() })
	return app
}

func startLookup(t *testing.T, app *App, externalID string) int64 {
	t.Helper()
	id, err := app.StartWorkflow(context.Background(), models.CreateWorkflowRequest{ExternalID: externalID, ExecutorGroup: "default",
		WorkflowType: "StartTest", BusinessKey: "bk-" + externalID, StateVars: map[string]string{"customer": "42"}})
	if err != nil {
		t.Fatalf("StartWorkflow: %v", err)
	}
	return id
}

func TestGetWorkflowByIDAndExternalID(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	id := startLookup(t, app, "order-1")

	for name, get := range map[string]func() (*models.WorkflowApiResponse, error){
		"id":         func() (*models.WorkflowApiResponse, error) { return app.GetWorkflow(ctx, id) },
		"externalId": func() (*models.WorkflowApiResponse, error) { return app.GetWorkflowByExternalID(ctx, "order-1") },
	} {
		wf, err := get()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if wf.ID != id || wf.ExternalID != "order-1" || wf.Status != "NEW" || wf.State != "Init" ||
			wf.StateVars["customer"] != "42" || wf.Archived {
			t.Errorf("%s: got %+v", name, wf)
		}
	}
}

func TestGetWorkflowNotFound(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	if _, err := app.GetWorkflow(ctx, 999999); !errors.Is(err, ErrWorkflowNotFound) {
		t.Errorf("GetWorkflow: err = %v, want ErrWorkflowNotFound", err)
	}
	if _, err := app.GetWorkflowByExternalID(ctx, "nope"); !errors.Is(err, ErrWorkflowNotFound) {
		t.Errorf("GetWorkflowByExternalID: err = %v, want ErrWorkflowNotFound", err)
	}
}

// An archived workflow is still found, by id and by external id, and is marked archived.
func TestGetWorkflowFallsBackToArchive(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	id := startLookup(t, app, "old-order")
	old := time.Now().Add(-90 * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05.000")
	if _, err := app.DB.Exec(`UPDATE workflow SET status = 'FINISHED', modified = ? WHERE id = ?`, old, id); err != nil {
		t.Fatal(err)
	}
	if n, err := app.Repos.Archive.ArchiveBatch("default", time.Now().Add(-30*24*time.Hour), 10); err != nil || n != 1 {
		t.Fatalf("ArchiveBatch = %d, %v", n, err)
	}
	byID, err := app.GetWorkflow(ctx, id)
	if err != nil || !byID.Archived || byID.Status != "FINISHED" {
		t.Errorf("GetWorkflow = %+v, %v; want the archived workflow", byID, err)
	}
	byExt, err := app.GetWorkflowByExternalID(ctx, "old-order")
	if err != nil || byExt.ID != id || !byExt.Archived {
		t.Errorf("GetWorkflowByExternalID = %+v, %v; want the archived workflow", byExt, err)
	}
}

func TestSignalByExternalID(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	id := startLookup(t, app, "order-2")
	signalID, err := app.SignalByExternalID(ctx, "order-2", models.SignalRequest{Name: "approve", Payload: map[string]string{"ok": "yes"}})
	if err != nil || signalID == 0 {
		t.Fatalf("SignalByExternalID = %d, %v", signalID, err)
	}
	pending, err := app.Repos.Workflows.PendingSignals(id)
	if err != nil || len(pending) != 1 || pending[0].Name != "approve" {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	if _, err := app.SignalByExternalID(ctx, "nope", models.SignalRequest{Name: "x"}); !errors.Is(err, ErrWorkflowNotFound) {
		t.Errorf("unknown external id: err = %v, want ErrWorkflowNotFound", err)
	}
}
