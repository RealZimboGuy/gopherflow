package mysql

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/test/integration"
	"github.com/RealZimboGuy/gopherflow/test/integration/common"
)

// TestMaintenanceAndArchive runs the shared maintenance checks: the built-in
// workflow archives an old finished workflow, the archive is searchable and
// restorable, and the archive repository SQL works on this database.
func TestMaintenanceAndArchive(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) {
		common.UseFastOrphanRelease(t)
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

		common.RunMaintenanceChecks(t, db, fmt.Sprintf("http://localhost:%d", port))
		common.RunOrphanReleaseCheck(t, db, fmt.Sprintf("http://localhost:%d", port))
	})
}
