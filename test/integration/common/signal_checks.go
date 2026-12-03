package common

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// ApprovalWorkflow works for 2 seconds in Init, then waits an hour in Wait for the state variable
// approved=yes, which a signal delivers.
type ApprovalWorkflow struct{ core.BaseWorkflow }

func (w *ApprovalWorkflow) InitialState() string                 { return "Init" }
func (w *ApprovalWorkflow) Description() string                  { return "waits for an approval signal" }
func (w *ApprovalWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *ApprovalWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *ApprovalWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (w *ApprovalWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{"Init": {"Wait"}, "Wait": {"Wait", "Done"}}
}
func (w *ApprovalWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Init", StateType: models.StateStart}, {Name: "Wait", StateType: models.StateNormal}, {Name: "Done", StateType: models.StateEnd}}
}
func (w *ApprovalWorkflow) Init(ctx context.Context) (*models.NextState, error) {
	time.Sleep(2 * time.Second)
	return &models.NextState{Name: "Wait", NextExecutionOffset: "1 hour"}, nil
}
func (w *ApprovalWorkflow) Wait(ctx context.Context) (*models.NextState, error) {
	if w.StateVariables["approved"] == "yes" {
		return &models.NextState{Name: "Done"}, nil
	}
	return &models.NextState{Name: "Wait", NextExecutionOffset: "1 hour"}, nil
}

// CheckSignalDuringRunIsNotLost sends a signal while the workflow's first run is still working. The run
// ends with an hour-long wait, but the signal must make the workflow run again at once and finish with the
// payload in its state variables.
func CheckSignalDuringRunIsNotLost(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "2")
	insertDue(t, db, "ApprovalWorkflow", "approval-1", time.Now().UTC().Add(-time.Minute))
	var id int64
	if err := db.QueryRow(`SELECT id FROM workflow WHERE external_id = 'approval-1'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	wm := StartBareEngine(ctx, db, map[string]func() core.Workflow{"ApprovalWorkflow": func() core.Workflow { return &ApprovalWorkflow{} }})
	defer func() { cancel(); <-wm.Done() }()

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'approval-1' AND status = 'EXECUTING'`, 1, 10*time.Second)
	if _, err := wm.SendSignal(context.Background(), id, models.SignalRequest{Name: "approve", Payload: map[string]string{"approved": "yes"}}); err != nil {
		t.Fatalf("SendSignal: %v", err)
	}
	// The run has up to 2s left; allow 5s after that.
	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'approval-1' AND status = 'FINISHED'`, 1, 7*time.Second)

	var raw string
	if err := db.QueryRow(`SELECT state_vars FROM workflow WHERE id = ` + itoa(id)).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{}
	_ = json.Unmarshal([]byte(raw), &vars)
	if vars["approved"] != "yes" || vars["lastSignal"] != "approve" {
		t.Errorf("state vars = %s, want approved=yes and lastSignal=approve", raw)
	}
	var pending int
	if err := db.QueryRow(`SELECT COUNT(*) FROM workflow_signal WHERE workflow_id = ` + itoa(id) + ` AND consumed IS NULL`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != 0 {
		t.Errorf("%d signals left undelivered", pending)
	}
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }
