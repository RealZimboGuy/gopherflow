package common

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// SleepyWorkflow spends two seconds in Init, then finishes.
type SleepyWorkflow struct{ core.BaseWorkflow }

func (w *SleepyWorkflow) InitialState() string                 { return "Init" }
func (w *SleepyWorkflow) Description() string                  { return "sleeps two seconds" }
func (w *SleepyWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *SleepyWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *SleepyWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (w *SleepyWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{"Init": {"Done"}}
}
func (w *SleepyWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Init", StateType: models.StateStart}, {Name: "Done", StateType: models.StateEnd}}
}
func (w *SleepyWorkflow) Init(ctx context.Context) (*models.NextState, error) {
	time.Sleep(2 * time.Second)
	return &models.NextState{Name: "Done"}, nil
}

// CheckGracefulShutdownHandsBackWork needs an app with one worker and SleepyWorkflow registered, running
// under ctx (cancel stops it, runDone closes when Run returns). It starts five sleepy workflows, cancels once
// the first is executing, and checks that Run waits for that one to finish while the other four are handed
// back (IN_PROGRESS, no executor) for another node to run.
func CheckGracefulShutdownHandsBackWork(t *testing.T, app *gopherflow.App, cancel context.CancelFunc, runDone <-chan struct{}, openDB func() *sql.DB) {
	t.Helper()
	ctx := context.Background()
	var ids []int64
	for i := 0; i < 5; i++ {
		id, err := app.StartWorkflow(ctx, models.CreateWorkflowRequest{ExternalID: fmt.Sprintf("sleepy-%d", i), ExecutorGroup: "default", WorkflowType: "SleepyWorkflow", BusinessKey: "bk"})
		if err != nil {
			t.Fatalf("StartWorkflow %d: %v", i, err)
		}
		ids = append(ids, id)
	}

	db := openDB()
	defer db.Close()
	deadline := time.Now().Add(15 * time.Second)
	for {
		var executing int
		if err := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE workflow_type = 'SleepyWorkflow' AND status = 'EXECUTING'`).Scan(&executing); err != nil {
			t.Fatal(err)
		}
		if executing > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no sleepy workflow started")
		}
		time.Sleep(50 * time.Millisecond)
	}

	cancel()
	select {
	case <-runDone:
	case <-time.After(20 * time.Second):
		t.Fatal("Run did not return after cancel")
	}

	check := openDB()
	defer check.Close()
	rows, err := check.Query(`SELECT id, status, executor_id FROM workflow WHERE workflow_type = 'SleepyWorkflow' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	finished, handedBack := 0, 0
	for rows.Next() {
		var id int64
		var status string
		var executor sql.NullInt64
		if err := rows.Scan(&id, &status, &executor); err != nil {
			t.Fatal(err)
		}
		switch {
		case status == "FINISHED":
			finished++
		case (status == "IN_PROGRESS" || status == "NEW") && !executor.Valid:
			handedBack++
		default:
			t.Errorf("workflow %d after shutdown: status %s executor %v; want FINISHED, or handed back with no executor", id, status, executor)
		}
	}
	if finished != 1 || handedBack != 4 {
		t.Errorf("after shutdown: %d finished, %d handed back; want 1 and 4", finished, handedBack)
	}
}
