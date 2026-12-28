package gopherflow

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

func TestSetupWiresTheAppAgainstSQLite(t *testing.T) {
	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "setup.db"))

	prevMux := http.DefaultServeMux
	host := http.NewServeMux()
	http.DefaultServeMux = host
	t.Cleanup(func() { http.DefaultServeMux = prevMux })

	registry := map[string]func() core.Workflow{}
	app := Setup(registry)

	if app == nil {
		t.Fatal("Setup returned nil")
	}
	if app.DB == nil {
		t.Fatal("Setup did not open a database")
	}
	if err := app.DB.Ping(); err != nil {
		t.Fatalf("the database is not usable: %v", err)
	}
	if app.Manager == nil {
		t.Error("Setup did not build a workflow manager")
	}
	if app.Repos.Workflows == nil || app.Repos.Actions == nil ||
		app.Repos.Executors == nil || app.Repos.Definitions == nil || app.Repos.Users == nil {
		t.Error("Setup did not wire all repositories")
	}

	// Migrations must have run: the seeded admin user is present.
	admin, err := app.Repos.Users.FindByUsername("admin")
	if err != nil {
		t.Fatalf("FindByUsername: %v", err)
	}
	if admin == nil {
		t.Error("migrations did not run; the seeded admin user is missing")
	}

	if _, pattern := host.Handler(httptest.NewRequest(http.MethodGet, "/healthz", nil)); pattern != "" {
		t.Errorf("Setup registered %q on the host mux", pattern)
	}
	app.Shutdown()
	if http.DefaultServeMux != host {
		t.Error("Shutdown replaced the host mux")
	}
}

func TestAppRoutesAreIsolated(t *testing.T) {
	prevMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = prevMux })
	http.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	newApp := func() *App {
		t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "routes.db"))
		return Setup(map[string]func() core.Workflow{})
	}
	first := newApp()
	second := newApp()
	defer second.Shutdown()

	checkHealth := func(handler http.Handler, want int) {
		t.Helper()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if rec.Code != want {
			t.Errorf("GET /healthz returned %d, want %d", rec.Code, want)
		}
	}
	checkHealth(first.Handler(), http.StatusOK)
	checkHealth(http.DefaultServeMux, http.StatusNoContent)
	first.Shutdown()
	checkHealth(first.Handler(), http.StatusServiceUnavailable)
	checkHealth(second.Handler(), http.StatusOK)
	checkHealth(http.DefaultServeMux, http.StatusNoContent)
}

func TestSetupRejectsAnUnknownDatabaseType(t *testing.T) {
	t.Setenv(config.DATABASE_TYPE, "ORACLE")

	defer func() {
		if recover() == nil {
			t.Error("Setup accepted an unsupported database type; want a panic")
		}
	}()

	_ = Setup(map[string]func() core.Workflow{})
}

func TestSetupRejectsAMissingDatabaseType(t *testing.T) {
	t.Setenv(config.DATABASE_TYPE, "")

	defer func() {
		if recover() == nil {
			t.Error("Setup accepted an empty database type; want a panic")
		}
	}()

	_ = Setup(map[string]func() core.Workflow{})
}
