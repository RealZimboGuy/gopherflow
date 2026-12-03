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

// FanOutParent spawns two InstantWorkflow children, then waits for them with WaitForChildren and an hour-long
// recheck, so it only finishes quickly if the engine wakes it when the children end.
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
		Name:                "Wait",
		NextExecutionOffset: "1 hour",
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
}
