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
}
