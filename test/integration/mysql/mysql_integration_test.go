package mysql

import (
	"database/sql"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/workflows"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/test/integration"
	"github.com/RealZimboGuy/gopherflow/test/integration/common"
)

func TestStartupAppAndGetExecutor(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) {

		clock := integration.NewFakeClock(time.Now())
		gopherflow.SetupLoggerWithClock(slog.LevelWarn, clock)
		workflowRegistry := map[string]func() core.Workflow{
			"DemoWorkflow": func() core.Workflow {
				return &workflows.DemoWorkflow{
					Clock: clock,
				}
			},
			"GetIpWorkflow": func() core.Workflow {
				return &workflows.GetIpWorkflow{}
			},
		}
		app := gopherflow.SetupWithClock(workflowRegistry, clock)

		// Start the app in a goroutine so it doesn't block
		go func() {
			if err := app.Run(t.Context()); err != nil {
				slog.Error("Engine exited with error", "error", err)
			}
		}()
		common.WaitForHTTP(t, port)

		//wait 3 seconds
		time.Sleep(3 * time.Second)

		clock.Add(time.Duration(8) * time.Minute)

		// The engine registers its executor asynchronously after the HTTP
		// server comes up, so poll rather than racing a single request.
		executors := common.WaitForExecutors(t, port, 30*time.Second)
		// ---- Assertions ----
		if len(executors) != 1 {
			t.Errorf("Expected at least one executor, got none")
		} else {
			t.Logf("Got %d executors: %+v", len(executors), executors)
			//validate that the id, name, started, last active are set
			for _, e := range executors {
				if e.ID == 0 {
					t.Errorf("Executor ID is 0")
				}
				if e.Name == "" {
					t.Errorf("Executor name is empty")
				}
				if e.Started.IsZero() {
					t.Errorf("Executor started time is zero")
				}
			}
		}

	})

}

// TestExecutorStatsRecorded runs a workflow with a one second stats flush
// interval, then checks that the executor and its executor_stats row were
// written, that the repository queries behind the executors page work against
// this database, and that the page lists the executor.
func TestExecutorStatsRecorded(t *testing.T) {
	t.Setenv("GFLOW_ENGINE_STATS_FLUSH_INTERVAL", "1s")
	RunTestWithSetup(t, func(t *testing.T, port int) {
		clock := integration.NewFakeClock(time.Now())
		gopherflow.SetupLoggerWithClock(slog.LevelWarn, clock)
		workflowRegistry := map[string]func() core.Workflow{
			"QuickWorkflow": func() core.Workflow {
				return &common.QuickWorkflow{}
			},
		}
		app := gopherflow.SetupWithClock(workflowRegistry, clock)

		go func() {
			if err := app.Run(t.Context()); err != nil {
				slog.Error("Engine exited with error", "error", err)
			}
		}()
		common.WaitForHTTP(t, port)

		dsn := strings.TrimPrefix(os.Getenv("GFLOW_DATABASE_URL"), "mysql://")
		db, err := sql.Open("mysql", dsn)
		if err != nil {
			t.Fatalf("open database: %v", err)
		}
		defer db.Close()

		common.VerifyExecutorStats(t, port, db)
	})
}
