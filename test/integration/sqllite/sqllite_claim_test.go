package sqllite

import (
	"database/sql"
	"os"
	"testing"

	"github.com/RealZimboGuy/gopherflow/test/integration/common"
	_ "github.com/golang-migrate/migrate/v4/database/sqlite"
)

func openClaimDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("GFLOW_DATABASE_SQLLITE_FILE_NAME") + "?_busy_timeout=10000&_pragma=journal_mode(WAL)"
	common.MigrateUp(t, "sqllite3", "sqlite://"+dsn)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestNodeSkipsUnknownTypes(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckNodeSkipsUnknownTypes(t, openClaimDB(t)) })
}

func TestParentWakesWhenLastChildFinishes(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckParentWakesWhenLastChildFinishes(t, openClaimDB(t)) })
}

func TestSignalDuringRunIsNotLost(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckSignalDuringRunIsNotLost(t, openClaimDB(t)) })
}

func TestArchivedLookupByExternalID(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckArchivedLookupByExternalID(t, openClaimDB(t)) })
}

func TestSignalReopensFinishedWorkflow(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckSignalReopensFinishedWorkflow(t, openClaimDB(t)) })
}

func TestLowPriorityCap(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckLowPriorityCap(t, openClaimDB(t)) })
}

func TestLowPriorityPaused(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckLowPriorityPaused(t, openClaimDB(t)) })
}

func TestLowPriorityKeptOnReopen(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckLowPriorityKeptOnReopen(t, openClaimDB(t)) })
}
