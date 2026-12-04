package gopherflow_test

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// The examples only compile; these tests run their workflows on a real engine so the patterns they show are
// known to work.

// RegionReportWorkflow is the child of ReportBatchWorkflow. A region named "broken" keeps failing.
type RegionReportWorkflow struct{ core.BaseWorkflow }

func (w *RegionReportWorkflow) Setup(wf *domain.Workflow)            { w.BaseWorkflow.Setup(wf) }
func (w *RegionReportWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *RegionReportWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *RegionReportWorkflow) InitialState() string                 { return "Build" }
func (w *RegionReportWorkflow) Description() string                  { return "one region's report" }
func (w *RegionReportWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 0, RetryIntervalMin: 10 * time.Millisecond, RetryIntervalMax: 10 * time.Millisecond}
}
func (w *RegionReportWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{"Build": {"Built"}}
}
func (w *RegionReportWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Build", StateType: models.StateStart}, {Name: "Built", StateType: models.StateEnd}}
}
func (w *RegionReportWorkflow) Build(ctx context.Context) (*models.NextState, error) {
	if w.StateVariables["region"] == "broken" {
		return nil, errors.New("no data for region")
	}
	return &models.NextState{Name: "Built"}, nil
}

func runExampleEngine(t *testing.T) *gopherflow.App {
	t.Helper()
	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "examples.db"))
	t.Setenv(config.ENGINE_CHECK_DB_INTERVAL, "200ms")
	t.Setenv(config.MAINTENANCE_ENABLED, "false")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	prevMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = prevMux })

	a := gopherflow.Setup(map[string]func() core.Workflow{
		"ExpenseWorkflow":      func() core.Workflow { return &ExpenseWorkflow{} },
		"ReportBatchWorkflow":  func() core.Workflow { return &ReportBatchWorkflow{} },
		"RegionReportWorkflow": func() core.Workflow { return &RegionReportWorkflow{} },
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = a.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return a
}

func waitFor(t *testing.T, a *gopherflow.App, id int64, status string, states ...string) *models.WorkflowApiResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		wf, err := a.WaitForState(ctx, id, states, 50*time.Millisecond)
		if err != nil {
			got, _ := a.GetWorkflow(context.Background(), id)
			t.Fatalf("workflow %d never reached %s in %v: %v (now %+v)", id, status, states, err, got)
		}
		if wf.Status == status {
			return wf
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestExampleExpenseWorkflowRuns(t *testing.T) {
	a := runExampleEngine(t)
	ctx := context.Background()
	start := models.CreateWorkflowRequest{ExternalID: "expense-881", ExecutorGroup: "default", WorkflowType: "ExpenseWorkflow",
		BusinessKey: "expense-881", StateVars: map[string]string{"amount": "120.00"}}
	id, err := a.StartWorkflow(ctx, start)
	if err != nil {
		t.Fatal(err)
	}
	// It waits for the decision without failing.
	waitFor(t, a, id, "IN_PROGRESS", "AwaitDecision")

	if _, err := a.SignalByExternalID(ctx, "expense-881", models.SignalRequest{Name: "decision",
		Payload: map[string]string{"decision": "approve", "manager": "lee"}}); err != nil {
		t.Fatal(err)
	}
	wf := waitFor(t, a, id, "FINISHED", "Paid")
	if wf.StateVars["manager"] != "lee" || wf.StateVars["lastSignal"] != "decision" {
		t.Errorf("state vars after the signal = %v", wf.StateVars)
	}

	// A signal with a State reopens the finished workflow there.
	if _, err := a.SignalByExternalID(ctx, "expense-881", models.SignalRequest{Name: "refund", State: "Refund"}); err != nil {
		t.Fatalf("refund signal to a FINISHED workflow: %v", err)
	}
	waitFor(t, a, id, "FINISHED", "Refunded")

	// Starting it again with the same external id creates nothing.
	if again, err := a.StartWorkflow(ctx, start); err != nil || again != id {
		t.Errorf("second StartWorkflow = (%d, %v), want (%d, nil)", again, err, id)
	}
}

func TestExampleReportBatchWorkflowRuns(t *testing.T) {
	a := runExampleEngine(t)
	ctx := context.Background()
	for _, tc := range []struct{ regions, wantLog string }{
		{"north,south", ""},
		{"north,broken", "1 of 2 regions failed"},
	} {
		id, err := a.StartWorkflow(ctx, models.CreateWorkflowRequest{ExternalID: "batch-" + tc.regions, ExecutorGroup: "default",
			WorkflowType: "ReportBatchWorkflow", BusinessKey: "b", StateVars: map[string]string{"regions": tc.regions}, Priority: "low"})
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, a, id, "FINISHED", "Done")
		actions, err := a.GetActions(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		visitedSomeFailed := false
		for _, act := range actions {
			visitedSomeFailed = visitedSomeFailed || (act.Type == "LOG" && act.Name == "Done" && len(tc.wantLog) > 0 &&
				len(act.Text) >= len(tc.wantLog) && act.Text[:len(tc.wantLog)] == tc.wantLog)
		}
		if (tc.wantLog != "") != visitedSomeFailed {
			t.Errorf("regions %q: SomeFailed log found = %v, want %v (actions %+v)", tc.regions, visitedSomeFailed, tc.wantLog != "", actions)
		}
	}
}
