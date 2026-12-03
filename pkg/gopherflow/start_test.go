package gopherflow

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// startTestWorkflow goes Init -> Done in one run.
type startTestWorkflow struct{ core.BaseWorkflow }

func (w *startTestWorkflow) InitialState() string                 { return "Init" }
func (w *startTestWorkflow) Description() string                  { return "start test" }
func (w *startTestWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *startTestWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *startTestWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (w *startTestWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{"Init": {"Done"}}
}
func (w *startTestWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Init", StateType: models.StateStart}, {Name: "Done", StateType: models.StateEnd}}
}
func (w *startTestWorkflow) Init(ctx context.Context) (*models.NextState, error) {
	return &models.NextState{Name: "Done"}, nil
}

func TestAppStartWorkflowRuns(t *testing.T) {
	t.Setenv(config.DATABASE_TYPE, config.DATABASE_TYPE_SQLLITE)
	t.Setenv(config.DATABASE_SQLLITE_FILE_NAME, filepath.Join(t.TempDir(), "start.db"))
	t.Setenv(config.ENGINE_CHECK_DB_INTERVAL, "200ms")
	t.Setenv(config.MAINTENANCE_ENABLED, "false")
	t.Setenv("HTTP_ADDR", "127.0.0.1:0")
	prevMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux() // Setup registers its routes here; start from an empty mux
	t.Cleanup(func() { http.DefaultServeMux = prevMux })

	app := Setup(map[string]func() core.Workflow{"StartTest": func() core.Workflow { return &startTestWorkflow{} }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = app.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })

	req := models.CreateWorkflowRequest{ExternalID: "start-1", ExecutorGroup: "default", WorkflowType: "StartTest", BusinessKey: "bk"}
	id, err := app.StartWorkflow(ctx, req)
	if err != nil {
		t.Fatalf("StartWorkflow: %v", err)
	}
	again, err := app.StartWorkflow(ctx, req)
	if err != nil || again != id {
		t.Fatalf("second StartWorkflow = (%d, %v), want (%d, nil)", again, err, id)
	}

	bad := req
	bad.WorkflowType = "Nope"
	var invalid *InvalidCreateError
	if _, err := app.StartWorkflow(ctx, bad); !errors.As(err, &invalid) {
		t.Errorf("unknown type: err = %v, want *InvalidCreateError", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		wf, err := app.Repos.Workflows.FindByID(id)
		if err == nil && wf != nil && wf.Status == "FINISHED" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	wf, _ := app.Repos.Workflows.FindByID(id)
	t.Fatalf("workflow did not finish: %+v", wf)
}
