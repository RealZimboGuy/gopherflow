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

// FanOutParent spawns two InstantWorkflow children and moves straight on to Wait in the same run, then waits
// for them with WaitForChildren and an hour-long recheck. It must not finish before its children, and only
// finishes quickly if the engine wakes it when they end.
type FanOutParent struct{ core.BaseWorkflow }

func (w *FanOutParent) InitialState() string                 { return "Spawn" }
func (w *FanOutParent) Description() string                  { return "fan-out / fan-in" }
func (w *FanOutParent) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *FanOutParent) GetStateVariables() map[string]string { return w.StateVariables }
func (w *FanOutParent) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (w *FanOutParent) StateTransitions() map[string][]string {
	return map[string][]string{"Spawn": {"Wait"}, "Wait": {"Wait", "Done"}}
}
func (w *FanOutParent) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Spawn", StateType: models.StateStart}, {Name: "Wait", StateType: models.StateNormal}, {Name: "Done", StateType: models.StateEnd}}
}
func (w *FanOutParent) Spawn(ctx context.Context) (*models.NextState, error) {
	id := w.WorkflowState.ID
	return &models.NextState{
		Name: "Wait", // no offset: Wait runs in this same run, as in the README
		ChildWorkflows: []models.ChildWorkflowRequest{
			gopherflow.CreateChildWorkflowRequest("InstantWorkflow", fmt.Sprintf("child-a-%d", id), nil),
			gopherflow.CreateChildWorkflowRequest("InstantWorkflow", fmt.Sprintf("child-b-%d", id), nil),
		},
	}, nil
}
func (w *FanOutParent) Wait(ctx context.Context) (*models.NextState, error) {
	return w.WaitForChildren("Done", "", "1 hour"), nil
}

// CheckParentWakesWhenLastChildFinishes runs a FanOutParent whose children never wake it themselves. The
// parent must finish within seconds, not after its hour-long recheck.
func CheckParentWakesWhenLastChildFinishes(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "4")
	t.Setenv("GFLOW_ENGINE_BATCH_SIZE", "10")
	insertDue(t, db, "FanOutParent", "fan-parent", time.Now().UTC().Add(-time.Minute))
	ctx, cancel := context.WithCancel(context.Background())
	a := StartBareEngine(ctx, db, map[string]func() core.Workflow{
		"FanOutParent":    func() core.Workflow { return &FanOutParent{} },
		"InstantWorkflow": func() core.Workflow { return &InstantWorkflow{} },
	})
	defer func() { cancel(); <-a.Done() }()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'fan-parent' AND status = 'FINISHED'`, 1, 15*time.Second)

	// The parent must not have finished before its children did.
	var early int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workflow c JOIN workflow p ON c.parent_workflow_id = p.id
		WHERE p.external_id = 'fan-parent' AND (c.status <> 'FINISHED' OR c.modified > p.modified)`).Scan(&early); err != nil {
		t.Fatal(err)
	}
	var children int
	_ = db.QueryRow(`SELECT COUNT(*) FROM workflow c JOIN workflow p ON c.parent_workflow_id = p.id WHERE p.external_id = 'fan-parent'`).Scan(&children)
	if children != 2 || early != 0 {
		t.Errorf("children = %d (want 2), finished after the parent = %d (want 0)", children, early)
	}
}
