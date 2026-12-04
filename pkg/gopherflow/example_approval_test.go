package gopherflow_test

import (
	"context"
	"log/slog"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// ExpenseWorkflow waits for a manager's decision, which arrives as a signal, and handles a refund requested
// after it has finished.
type ExpenseWorkflow struct {
	core.BaseWorkflow
}

var _ core.Workflow = (*ExpenseWorkflow)(nil)

func (w *ExpenseWorkflow) Setup(wf *domain.Workflow)            { w.BaseWorkflow.Setup(wf) }
func (w *ExpenseWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *ExpenseWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *ExpenseWorkflow) InitialState() string                 { return "Submit" }
func (w *ExpenseWorkflow) Description() string                  { return "Expense claim with approval" }

func (w *ExpenseWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 5, RetryIntervalMin: 10 * time.Second, RetryIntervalMax: 10 * time.Minute}
}

func (w *ExpenseWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{
		"Submit":        {"AwaitDecision"},
		"AwaitDecision": {"AwaitDecision", "Pay", "Rejected"}, // lists itself: it waits
		"Pay":           {"Paid"},
		"Refund":        {"Refunded"}, // reached only by a signal, after Paid
	}
}

func (w *ExpenseWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{
		{Name: "Submit", StateType: models.StateStart},
		{Name: "AwaitDecision", StateType: models.StateNormal},
		{Name: "Pay", StateType: models.StateNormal},
		{Name: "Paid", StateType: models.StateEnd},
		{Name: "Rejected", StateType: models.StateEnd},
		{Name: "Refund", StateType: models.StateNormal},
		{Name: "Refunded", StateType: models.StateEnd},
	}
}

func (w *ExpenseWorkflow) Submit(ctx context.Context) (*models.NextState, error) {
	slog.InfoContext(ctx, "expense submitted", "amount", w.StateVariables["amount"])
	return &models.NextState{Name: "AwaitDecision"}, nil
}

// AwaitDecision is the guard. It never assumes the signal has arrived: until the decision is in the state
// variables it waits, with a long offset as a safety net. The signal wakes it at once.
func (w *ExpenseWorkflow) AwaitDecision(ctx context.Context) (*models.NextState, error) {
	switch w.StateVariables["decision"] {
	case "approve":
		return &models.NextState{Name: "Pay"}, nil
	case "reject":
		return &models.NextState{Name: "Rejected", ActionLog: "rejected by " + w.StateVariables["manager"]}, nil
	}
	return &models.NextState{Name: "AwaitDecision", NextExecutionOffset: "1 day"}, nil
}

func (w *ExpenseWorkflow) Pay(ctx context.Context) (*models.NextState, error) {
	// Pass the external id as the idempotency key: this state may run more than once.
	if err := payOut(ctx, w.WorkflowState.ExternalID, w.StateVariables["amount"]); err != nil {
		return nil, err // retried with back-off, FAILED once the retries are used up
	}
	return &models.NextState{Name: "Paid"}, nil
}

func (w *ExpenseWorkflow) Refund(ctx context.Context) (*models.NextState, error) {
	if err := refund(ctx, w.WorkflowState.ExternalID+"-refund", w.StateVariables["amount"]); err != nil {
		return nil, err
	}
	return &models.NextState{Name: "Refunded"}, nil
}

func payOut(ctx context.Context, idempotencyKey, amount string) error { return nil }
func refund(ctx context.Context, idempotencyKey, amount string) error { return nil }

// Example_waitForASignal starts a workflow that waits for a decision, delivers the decision with a signal,
// and later reopens the finished workflow with another signal.
func Example_waitForASignal() {
	ctx := context.Background()
	app := gopherflow.Setup(map[string]func() core.Workflow{
		"ExpenseWorkflow": func() core.Workflow { return &ExpenseWorkflow{} },
	})
	go func() { _ = app.Run(ctx) }()

	// The external id comes from the business event, so a repeated request starts nothing new.
	id, err := app.StartWorkflow(ctx, models.CreateWorkflowRequest{
		ExternalID:    "expense-881",
		ExecutorGroup: "default",
		WorkflowType:  "ExpenseWorkflow",
		BusinessKey:   "expense-881",
		StateVars:     map[string]string{"amount": "120.00"},
	})
	if err != nil {
		slog.Error("start", "error", err)
		return
	}

	// Later, from an HTTP handler or a message consumer: deliver the decision.
	_, err = app.SignalByExternalID(ctx, "expense-881", models.SignalRequest{
		Name:    "decision",
		Payload: map[string]string{"decision": "approve", "manager": "lee"},
	})
	if err != nil {
		slog.Error("signal", "error", err)
		return
	}

	// Wait for an end state, bounded by a deadline.
	wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	wf, err := app.WaitForState(wctx, id, []string{"Paid", "Rejected"}, time.Second)
	if err != nil {
		slog.Error("wait", "error", err)
		return
	}
	slog.Info("expense settled", "state", wf.State)

	// Weeks later a refund is requested. The workflow is FINISHED; a signal with a State reopens it there.
	_, err = app.SignalByExternalID(ctx, "expense-881", models.SignalRequest{
		Name:  "refund",
		State: "Refund",
	})
	if err != nil {
		slog.Error("refund", "error", err)
	}
}
