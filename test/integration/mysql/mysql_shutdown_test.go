package mysql

import (
	"context"
	"database/sql"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/test/integration/common"
)

func TestGracefulShutdownHandsBackWork(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) {
		t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "1")
		t.Setenv("GFLOW_ENGINE_CHECK_DB_INTERVAL", "100ms")
		gopherflow.SetupLogger(slog.LevelWarn)
		app := gopherflow.Setup(map[string]func() core.Workflow{
			"SleepyWorkflow": func() core.Workflow { return &common.SleepyWorkflow{} },
		})
		ctx, cancel := context.WithCancel(context.Background())
		runDone := make(chan struct{})
		go func() { _ = app.Run(ctx); close(runDone) }()
		common.WaitForHTTP(t, port)

		common.CheckGracefulShutdownHandsBackWork(t, app, cancel, runDone, func() *sql.DB {
			db, err := sql.Open("mysql", strings.TrimPrefix(os.Getenv("GFLOW_DATABASE_URL"), "mysql://"))
			if err != nil {
				t.Fatal(err)
			}
			return db
		})
	})
}
