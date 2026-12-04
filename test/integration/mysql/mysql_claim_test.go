package mysql

import (
	"database/sql"
	"os"
	"strings"
	"testing"

	"github.com/RealZimboGuy/gopherflow/test/integration/common"
)

func openClaimDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("mysql", strings.TrimPrefix(os.Getenv("GFLOW_DATABASE_URL"), "mysql://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestTwoNodesNeverDoubleRun(t *testing.T) {
	RunTestWithSetup(t, func(t *testing.T, port int) { common.CheckTwoNodesNeverDoubleRun(t, openClaimDB(t)) })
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
