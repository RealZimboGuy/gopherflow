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

// PaymentWorkflow pays (Init -> Paid, an end state) and handles a reversal (Reverse -> Reversed). Init takes
// 2 seconds when the state variable slow is "yes".
type PaymentWorkflow struct{ core.BaseWorkflow }

func (w *PaymentWorkflow) InitialState() string                 { return "Init" }
func (w *PaymentWorkflow) Description() string                  { return "payment with reversal" }
func (w *PaymentWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *PaymentWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *PaymentWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (w *PaymentWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{"Init": {"Paid"}, "Reverse": {"Reversed"}}
}
func (w *PaymentWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Init", StateType: models.StateStart}, {Name: "Paid", StateType: models.StateEnd},
		{Name: "Reverse", StateType: models.StateNormal}, {Name: "Reversed", StateType: models.StateEnd}}
}
func (w *PaymentWorkflow) Init(ctx context.Context) (*models.NextState, error) {
	if w.StateVariables["slow"] == "yes" {
		time.Sleep(2 * time.Second)
	}
	return &models.NextState{Name: "Paid"}, nil
}
func (w *PaymentWorkflow) Reverse(ctx context.Context) (*models.NextState, error) {
	w.StateVariables["refunded"] = w.StateVariables["reason"]
	return &models.NextState{Name: "Reversed"}, nil
}

// CheckSignalReopensFinishedWorkflow sends a reversal signal to a payment that has finished, and to one whose
// paying run is still going. Both must end in Reversed with the signal's payload handled.
func CheckSignalReopensFinishedWorkflow(t *testing.T, db *sql.DB) {
	t.Helper()
	t.Setenv("GFLOW_ENGINE_EXECUTOR_SIZE", "2")
	due := time.Now().UTC().Add(-time.Minute)
	insertDue(t, db, "PaymentWorkflow", "pay-done", due)
	insertDue(t, db, "PaymentWorkflow", "pay-slow", due)
	idOf := func(ext string) int64 {
		var id int64
		if err := db.QueryRow(`SELECT id FROM workflow WHERE external_id = '` + ext + `'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	done, slow := idOf("pay-done"), idOf("pay-slow")
	if _, err := db.Exec(`UPDATE workflow SET state_vars = '{"slow":"yes"}' WHERE id = ` + strconv.FormatInt(slow, 10)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	wm := StartBareEngine(ctx, db, map[string]func() core.Workflow{"PaymentWorkflow": func() core.Workflow { return &PaymentWorkflow{} }})
	defer func() { cancel(); <-wm.Done() }()

	reversal := models.SignalRequest{Name: "reversal", State: "Reverse", Payload: map[string]string{"reason": "chargeback"}}
	// The slow payment: signal while its paying run is still going.
	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'pay-slow' AND status = 'EXECUTING'`, 1, 10*time.Second)
	if _, err := wm.SendSignal(context.Background(), slow, reversal); err != nil {
		t.Fatalf("signal during run: %v", err)
	}
	// The quick payment: signal once it has finished as Paid.
	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id = 'pay-done' AND status = 'FINISHED' AND state = 'Paid'`, 1, 10*time.Second)
	if _, err := wm.SendSignal(context.Background(), done, reversal); err != nil {
		t.Fatalf("signal after finish: %v", err)
	}

	waitCount(t, db, `SELECT COUNT(*) FROM workflow WHERE external_id IN ('pay-done', 'pay-slow') AND status = 'FINISHED' AND state = 'Reversed'`, 2, 10*time.Second)
	for _, id := range []int64{done, slow} {
		var raw string
		if err := db.QueryRow(`SELECT state_vars FROM workflow WHERE id = ` + strconv.FormatInt(id, 10)).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		vars := map[string]string{}
		_ = json.Unmarshal([]byte(raw), &vars)
		if vars["refunded"] != "chargeback" || vars["lastSignal"] != "reversal" {
			t.Errorf("workflow %d state vars = %s, want refunded=chargeback lastSignal=reversal", id, raw)
		}
	}
}
