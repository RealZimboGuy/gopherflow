package common

import (
	"database/sql"
	"net/http"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

// UseFastOrphanRelease makes a node release orphaned workflows within seconds.
// Call it before the app is set up.
func UseFastOrphanRelease(t *testing.T) {
	t.Helper()
	t.Setenv(config.ENGINE_ORPHAN_WORKFLOWS_INTERVAL, "1s")
	t.Setenv(config.ENGINE_ORPHAN_WORKFLOWS_RELEASE_AFTER, "2s")
}

// RunOrphanReleaseCheck leaves a workflow in the state a failed write leaves it
// in (EXECUTING, held by the live node, nobody running it) and expects the node
// to release it and run it to the end. baseURL is like http://localhost:9019;
// the registry must contain QuickWorkflow and UseFastOrphanRelease must have
// been called before the app started.
func RunOrphanReleaseCheck(t *testing.T, db *sql.DB, baseURL string) {
	t.Helper()
	m := &maintenanceCheck{t: t, db: db, base: baseURL, client: &http.Client{Timeout: 15 * time.Second}, clock: core.NewRealClock()}

	id := m.createQuick("orphan-check")
	m.waitStatus(id, "FINISHED")

	var executorID int64
	if err := db.QueryRow(`SELECT max(id) FROM executors`).Scan(&executorID); err != nil {
		t.Fatalf("find executor: %v", err)
	}
	if _, err := db.Exec(m.q(`UPDATE workflow SET status = 'EXECUTING', state = 'Init', executor_id = ?, modified = ? WHERE id = ?`),
		executorID, m.timeArg(time.Now().Add(-10*time.Minute)), id); err != nil {
		t.Fatalf("strand workflow: %v", err)
	}

	waitFor(t, 30*time.Second, "the stranded workflow to be released", func() bool {
		return m.count(`SELECT count(*) FROM workflow_actions WHERE workflow_id = ? AND type = 'REPAIRED'`, id) == 1
	})
	// FINISHED is written a few writes before the executor id is cleared, so wait for both.
	waitFor(t, 30*time.Second, "the released workflow to reach its end state with no executor", func() bool {
		return m.count(`SELECT count(*) FROM workflow WHERE id = ? AND status = 'FINISHED' AND executor_id IS NULL AND state = 'Finish'`, id) == 1
	})
}
