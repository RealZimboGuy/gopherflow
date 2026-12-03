package gopherflow

import (
	"context"
	"database/sql"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// slowWorkflow spends one second in Init, signalling when it starts.
type slowWorkflow struct {
	startTestWorkflow
	started chan struct{}
}

func (w *slowWorkflow) Init(ctx context.Context) (*models.NextState, error) {
	close(w.started)
	time.Sleep(time.Second)
	return &models.NextState{Name: "Done"}, nil
}

func TestRunLetsTheRunningStateFinishOnCancel(t *testing.T) {
	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "shutdown.db"))
	t.Setenv(config.ENGINE_CHECK_DB_INTERVAL, "100ms")
	t.Setenv(config.MAINTENANCE_ENABLED, "false")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	prevMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = prevMux })

	started := make(chan struct{})
	app := Setup(map[string]func() core.Workflow{"Slow": func() core.Workflow { return &slowWorkflow{started: started} }})
	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() { _ = app.Run(ctx); close(runDone) }()

	id, err := app.StartWorkflow(ctx, models.CreateWorkflowRequest{ExternalID: "slow-1", ExecutorGroup: "default", WorkflowType: "Slow", BusinessKey: "bk"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the workflow never started")
	}
	cancel()
	select {
	case <-runDone:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}

	// Run returned: the state must have finished and been saved before the database was closed.
	db := openSQLite(t, config.GetSystemSettingString(config.DATABASE_SQLLITE_FILE_NAME))
	var status, state string
	if err := db.QueryRow(`SELECT status, state FROM workflow WHERE id = ?`, id).Scan(&status, &state); err != nil {
		t.Fatal(err)
	}
	if status != "FINISHED" || state != "Done" {
		t.Errorf("after shutdown: status %q state %q, want FINISHED Done", status, state)
	}
}

func openSQLite(t *testing.T, file string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteDSN(file))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
