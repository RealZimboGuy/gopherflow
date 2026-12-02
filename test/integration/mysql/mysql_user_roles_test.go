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

// TestUserRoles runs the shared role checks: the seeded admin is ADMIN, a read-only
// user created through the API can search but gets 403 on every change.
func TestUserRoles(t *testing.T) {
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

		common.RunUserRoleChecks(t, db, fmt.Sprintf("http://localhost:%d", port))
	})
}
