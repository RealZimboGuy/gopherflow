package sqllite

import (
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/test/integration"
	"github.com/RealZimboGuy/gopherflow/test/integration/common"
	_ "github.com/golang-migrate/migrate/v4/database/sqlite"
)

func TestDuplicateExternalIDMigration(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) {
		file := os.Getenv("GFLOW_DATABASE_SQLLITE_FILE_NAME")
		dsn := file + "?_busy_timeout=10000"
		db, err := sql.Open("sqlite", dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		migrateTo := func(v uint) { common.MigrateTo(t, "sqllite3", "sqlite://"+dsn, v) }
		migrateTo(7) // a fresh file: build the schema first
		common.CheckDuplicateExternalIDMigration(t, db, migrateTo)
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

		db, err := sql.Open("sqlite", os.Getenv("GFLOW_DATABASE_SQLLITE_FILE_NAME")+"?_busy_timeout=10000")
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		common.CheckConcurrentCreateSameExternalID(t, db, fmt.Sprintf("http://localhost:%d", port), "QuickWorkflow")
	})
}
