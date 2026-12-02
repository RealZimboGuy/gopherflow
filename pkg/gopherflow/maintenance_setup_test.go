package gopherflow

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/internal/maintenance"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

func setupForMaintenanceTest(t *testing.T, registry map[string]func() core.Workflow) *App {
	t.Helper()
	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "m.db"))
	prevMux := http.DefaultServeMux
	http.DefaultServeMux = new(http.ServeMux) // Setup registers routes; start each test clean
	t.Cleanup(func() { http.DefaultServeMux = prevMux })
	app := Setup(registry)
	t.Cleanup(app.Shutdown)
	return app
}

func TestSetupRegistersMaintenance(t *testing.T) {
	registry := map[string]func() core.Workflow{}
	app := setupForMaintenanceTest(t, registry)

	if len(registry) != 0 {
		t.Errorf("the caller's map was mutated: %v", registry)
	}
	if _, ok := (*app.Manager.WorkflowRegistry)[maintenance.WorkflowType]; !ok {
		t.Error("manager registry does not contain the maintenance workflow")
	}
	if app.Manager.ArchiveRepo == nil || app.Repos.Archive == nil {
		t.Error("archive repository not wired")
	}
	if !app.Manager.IsBuiltInWorkflow(maintenance.WorkflowType) {
		t.Error("built-in maintenance not marked as framework-owned")
	}
}

func TestSetupKeepsCallerOverride(t *testing.T) {
	called := false
	registry := map[string]func() core.Workflow{
		maintenance.WorkflowType: func() core.Workflow { called = true; return nil },
	}
	app := setupForMaintenanceTest(t, registry)

	(*app.Manager.WorkflowRegistry)[maintenance.WorkflowType]()
	if !called {
		t.Error("the caller's own registration was replaced")
	}
	if app.Manager.IsBuiltInWorkflow(maintenance.WorkflowType) {
		t.Error("caller-registered type must not be marked built-in")
	}
}

func maintenanceInstances(t *testing.T, app *App) int {
	t.Helper()
	var n int
	if err := app.DB.QueryRow(`SELECT COUNT(*) FROM workflow WHERE workflow_type = ?`,
		maintenance.WorkflowType).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEnsureMaintenanceSkippedForCallerRegisteredType(t *testing.T) {
	t.Setenv(config.MAINTENANCE_ENABLED, "true")
	registry := map[string]func() core.Workflow{
		maintenance.WorkflowType: func() core.Workflow { return nil },
	}
	app := setupForMaintenanceTest(t, registry)

	app.ensureMaintenance()
	if n := maintenanceInstances(t, app); n != 0 {
		t.Errorf("framework inserted %d maintenance instances over the caller's own workflow", n)
	}
}

func TestEnsureMaintenanceCreatesBuiltInInstance(t *testing.T) {
	t.Setenv(config.MAINTENANCE_ENABLED, "true")
	app := setupForMaintenanceTest(t, map[string]func() core.Workflow{})

	app.ensureMaintenance()
	if n := maintenanceInstances(t, app); n != 1 {
		t.Errorf("maintenance instances = %d, want 1", n)
	}
}
