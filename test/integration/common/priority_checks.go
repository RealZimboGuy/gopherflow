package common

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// insertDueWithPriority stores a due PaymentWorkflow with the given priority; slow makes its Init take 2s.
func insertDueWithPriority(t *testing.T, db *sql.DB, externalID string, priority int, slow bool) {
	t.Helper()
	repo := repository.NewWorkflowRepository(db, core.NewRealClock())
	now := time.Now().UTC()
	wf := &domain.Workflow{Status: "NEW", Created: now, Modified: now, NextActivation: sql.NullTime{Time: now.Add(-time.Minute), Valid: true},
		ExecutorGroup: "default", WorkflowType: "PaymentWorkflow", ExternalID: externalID, BusinessKey: "bk", Priority: priority}
	if slow {
		wf.StateVars = sql.NullString{String: `{"slow":"yes"}`, Valid: true}
	}
	if _, err := repo.Save(wf); err != nil {
		t.Fatalf("insert %s: %v", externalID, err)
	}
}

func paymentRegistry() map[string]func() core.Workflow {
	return map[string]func() core.Workflow{"PaymentWorkflow": func() core.Workflow { return &PaymentWorkflow{} }}
}

// CheckLowPriorityCap runs 6 slow low-priority workflows on a 4-worker node capped at 50%. No more than 2 may
// be claimed at once, and normal work that arrives while they run must finish before the backlog does.
func CheckLowPriorityCap(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "4")
	t.Setenv("GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT", "50")
	for i := 0; i < 6; i++ {
		insertDueWithPriority(t, db, fmt.Sprintf("low-%d", i), models.PriorityLow, true)
	}
	ctx, cancel := context.WithCancel(context.Background())
	wm := StartBareEngine(ctx, db, paymentRegistry())
	defer func() { cancel(); <-wm.Done() }()

	// Sample how many low-priority workflows are claimed (queued or running) until the backlog is done.
	var mu sync.Mutex
	maxHeld := 0
	stop := make(chan struct{})
	sampled := make(chan struct{})
	go func() {
		defer close(sampled)
		for {
			select {
			case <-stop:
				return
			case <-time.After(50 * time.Millisecond):
			}
			var n int
			if err := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE priority = 1 AND status IN ('SCHEDULED', 'EXECUTING')`).Scan(&n); err == nil {
				mu.Lock()
				maxHeld = max(maxHeld, n)
				mu.Unlock()
			}
		}
	}()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE priority = 1 AND status = 'EXECUTING'`, 2, 10*time.Second)
	insertDueWithPriority(t, db, "normal-0", models.PriorityNormal, false)
	insertDueWithPriority(t, db, "normal-1", models.PriorityNormal, false)
	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id IN ('normal-0', 'normal-1') AND status = 'FINISHED'`, 2, 3*time.Second)
	var lowDone int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE priority = 1 AND status = 'FINISHED'`).Scan(&lowDone); err != nil {
		t.Fatal(err)
	}
	if lowDone == 6 {
		t.Error("the whole backlog finished before the normal work; the test proves nothing")
	}

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE priority = 1 AND status = 'FINISHED'`, 6, 30*time.Second)
	close(stop)
	<-sampled
	mu.Lock()
	defer mu.Unlock()
	if maxHeld > 2 {
		t.Errorf("up to %d low-priority workflows were claimed at once; the cap is 2", maxHeld)
	}
	if maxHeld < 2 {
		t.Errorf("at most %d low-priority workflows ran at once; want the cap of 2 to be used", maxHeld)
	}
}

// CheckLowPriorityPaused sets the cap to 0: a due low-priority workflow must stay NEW while normal work runs.
func CheckLowPriorityPaused(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "4")
	t.Setenv("GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT", "0")
	insertDueWithPriority(t, db, "paused-low", models.PriorityLow, false)
	insertDueWithPriority(t, db, "paused-normal", models.PriorityNormal, false)
	ctx, cancel := context.WithCancel(context.Background())
	wm := StartBareEngine(ctx, db, paymentRegistry())
	defer func() { cancel(); <-wm.Done() }()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'paused-normal' AND status = 'FINISHED'`, 1, 10*time.Second)
	time.Sleep(3 * time.Second)
	var status string
	if err := db.QueryRow(`SELECT status FROM workflow WHERE external_id = 'paused-low'`).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "NEW" {
		t.Errorf("paused low-priority workflow is %s, want NEW", status)
	}
}

// CheckLowPriorityKeptOnReopen signals a finished low-priority payment to reverse; it must still be low
// priority once reversed.
func CheckLowPriorityKeptOnReopen(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "2")
	insertDueWithPriority(t, db, "reopen-low", models.PriorityLow, false)
	ctx, cancel := context.WithCancel(context.Background())
	wm := StartBareEngine(ctx, db, paymentRegistry())
	defer func() { cancel(); <-wm.Done() }()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'reopen-low' AND status = 'FINISHED' AND state = 'Paid'`, 1, 10*time.Second)
	var id int64
	if err := db.QueryRow(`SELECT id FROM workflow WHERE external_id = 'reopen-low'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := wm.SendSignal(context.Background(), id, models.SignalRequest{Name: "reversal", State: "Reverse"}); err != nil {
		t.Fatalf("signal: %v", err)
	}
	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'reopen-low' AND status = 'FINISHED' AND state = 'Reversed' AND priority = 1`, 1, 10*time.Second)
}
