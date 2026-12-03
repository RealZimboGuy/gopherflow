package common

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// InstantWorkflow goes from Init to Done in one step.
type InstantWorkflow struct{ core.BaseWorkflow }

func (w *InstantWorkflow) InitialState() string                 { return "Init" }
func (w *InstantWorkflow) Description() string                  { return "finishes at once" }
func (w *InstantWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *InstantWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *InstantWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (w *InstantWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{"Init": {"Done"}}
}
func (w *InstantWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Init", StateType: models.StateStart}, {Name: "Done", StateType: models.StateEnd}}
}
func (w *InstantWorkflow) Init(ctx context.Context) (*models.NextState, error) {
	return &models.NextState{Name: "Done"}, nil
}

// StartBareEngine runs a workflow engine (no HTTP server) on db until ctx is cancelled, the way a separate node
// would. The database type comes from GFLOW_DATABASE_TYPE.
func StartBareEngine(ctx context.Context, db *sql.DB, registry map[string]func() core.Workflow) *engine.WorkflowManager {
	clock := core.NewRealClock()
	wm := engine.NewWorkflowManager(repository.NewWorkflowRepository(db, clock), repository.NewWorkflowActionRepository(db, clock),
		repository.NewExecutorRepository(db, clock), repository.NewExecutorStatsRepository(db, clock),
		repository.NewWorkflowDefinitionRepository(db, clock), &registry, clock)
	go wm.StartEngine(ctx, 50*time.Millisecond)
	return wm
}

func insertDue(t *testing.T, db *sql.DB, workflowType, externalID string, due time.Time) {
	t.Helper()
	repo := repository.NewWorkflowRepository(db, core.NewRealClock())
	now := time.Now().UTC()
	if _, err := repo.Save(&domain.Workflow{Status: "NEW", Created: now, Modified: now, NextActivation: sql.NullTime{Time: due, Valid: true},
		ExecutorGroup: "default", WorkflowType: workflowType, ExternalID: externalID, BusinessKey: "bk", State: "Init"}); err != nil {
		t.Fatalf("insert %s: %v", externalID, err)
	}
}

func waitCount(t *testing.T, db *sql.DB, query string, want int, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	var got int
	for time.Now().Before(deadline) {
		if err := db.QueryRow(query).Scan(&got); err == nil && got >= want {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s: got %d, want %d within %v", query, got, want, within)
}

// CheckTwoNodesNeverDoubleRun runs two engines on one database over 200 due workflows. Every workflow must
// finish and be claimed exactly once.
func CheckTwoNodesNeverDoubleRun(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "4")
	t.Setenv("GFLOW_ENGINE_BATCH_SIZE", "10")
	due := time.Now().UTC().Add(-time.Minute)
	for i := 0; i < 200; i++ {
		insertDue(t, db, "InstantWorkflow", fmt.Sprintf("two-nodes-%d", i), due)
	}
	ctx, cancel := context.WithCancel(context.Background())
	registry := map[string]func() core.Workflow{"InstantWorkflow": func() core.Workflow { return &InstantWorkflow{} }}
	a := StartBareEngine(ctx, db, registry)
	b := StartBareEngine(ctx, db, registry)
	defer func() { cancel(); <-a.Done(); <-b.Done() }()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE workflow_type = 'InstantWorkflow' AND status = 'FINISHED'`, 200, 90*time.Second)

	var doubles int
	if err := db.QueryRow(`SELECT COUNT(*) FROM (SELECT workflow_id FROM workflow_actions WHERE type = 'SCHEDULED' GROUP BY workflow_id HAVING COUNT(*) > 1) d`).Scan(&doubles); err != nil {
		t.Fatal(err)
	}
	if doubles != 0 {
		t.Errorf("%d workflows were claimed more than once", doubles)
	}
}

// CheckNodeSkipsUnknownTypes fills the head of the queue with 50 due workflows of a type the node does not
// have. The node must still run the 5 workflows it does have within a few polls, and leave the others alone.
func CheckNodeSkipsUnknownTypes(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "2")
	t.Setenv("GFLOW_ENGINE_BATCH_SIZE", "10")
	old := time.Now().UTC().Add(-time.Hour)
	for i := 0; i < 50; i++ {
		insertDue(t, db, "Elsewhere", fmt.Sprintf("elsewhere-%d", i), old)
	}
	for i := 0; i < 5; i++ {
		insertDue(t, db, "InstantWorkflow", fmt.Sprintf("mine-%d", i), time.Now().UTC().Add(-time.Minute))
	}
	ctx, cancel := context.WithCancel(context.Background())
	a := StartBareEngine(ctx, db, map[string]func() core.Workflow{"InstantWorkflow": func() core.Workflow { return &InstantWorkflow{} }})
	defer func() { cancel(); <-a.Done() }()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE workflow_type = 'InstantWorkflow' AND status = 'FINISHED'`, 5, 15*time.Second)
	var touched int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workflow WHERE workflow_type = 'Elsewhere' AND (status <> 'NEW' OR executor_id IS NOT NULL)`).Scan(&touched); err != nil {
		t.Fatal(err)
	}
	if touched != 0 {
		t.Errorf("%d workflows of an unregistered type were claimed", touched)
	}
}
