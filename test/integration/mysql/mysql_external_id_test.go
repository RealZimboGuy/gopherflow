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

func TestDuplicateExternalIDMigration(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) {
		dsn := os.Getenv("GFLOW_DATABASE_URL")
		db, err := sql.Open("mysql", strings.TrimPrefix(dsn, "mysql://"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		common.CheckDuplicateExternalIDMigration(t, db, func(v uint) { common.MigrateTo(t, "mysql", dsn, v) })
	})
}

func TestConcurrentCreateSameExternalID(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) {
		clock := integration.NewFakeClock(time.Now())
		gopherflow.SetupLoggerWithClock(slog.LevelWarn, clock)
		app := gopherflow.SetupWithClock(map[string]func() core.Workflow{
			"QuickWorkflow": func() core.Workflow { return &common.QuickWorkflow{} },
		}, clock)
		go func() {
			if err := app.Run(t.Context()); err != nil {
				slog.Error("Engine exited with error", "error", err)
			}
		}()
		common.WaitForHTTP(t, port)

		db, err := sql.Open("mysql", strings.TrimPrefix(os.Getenv("GFLOW_DATABASE_URL"), "mysql://"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		common.CheckConcurrentCreateSameExternalID(t, db, fmt.Sprintf("http://localhost:%d", port), "QuickWorkflow")
	})
}
