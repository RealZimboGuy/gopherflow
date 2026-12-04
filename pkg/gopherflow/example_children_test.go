package gopherflow_test

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// ReportBatchWorkflow fans out one child per region and waits for them all.
type ReportBatchWorkflow struct {
	core.BaseWorkflow
}

var _ core.Workflow = (*ReportBatchWorkflow)(nil)

func (w *ReportBatchWorkflow) Setup(wf *domain.Workflow)            { w.BaseWorkflow.Setup(wf) }
func (w *ReportBatchWorkflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *ReportBatchWorkflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *ReportBatchWorkflow) InitialState() string                 { return "Split" }
func (w *ReportBatchWorkflow) Description() string                  { return "Builds one report per region" }

func (w *ReportBatchWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 3, RetryIntervalMin: 30 * time.Second, RetryIntervalMax: 5 * time.Minute}
}

func (w *ReportBatchWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{
		"Split":      {"WaitForAll"},
		"WaitForAll": {"WaitForAll", "Done", "SomeFailed"}, // WaitForChildren needs all three
		"SomeFailed": {"Done"},
	}
}

func (w *ReportBatchWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{
		{Name: "Split", StateType: models.StateStart},
		{Name: "WaitForAll", StateType: models.StateNormal},
		{Name: "SomeFailed", StateType: models.StateNormal},
		{Name: "Done", StateType: models.StateEnd},
	}
}

// Split creates the children. They are created when the state completes, in this workflow's executor
// group and with its priority.
func (w *ReportBatchWorkflow) Split(ctx context.Context) (*models.NextState, error) {
	var children []models.ChildWorkflowRequest
	for _, region := range strings.Split(w.StateVariables["regions"], ",") {
		children = append(children, gopherflow.CreateChildWorkflowRequest(
			"RegionReportWorkflow",
			fmt.Sprintf("%s/%s", w.WorkflowState.BusinessKey, region),
			map[string]string{"region": region},
		))
	}
	return &models.NextState{Name: "WaitForAll", ChildWorkflows: children}, nil
}

// WaitForAll is woken each time a child ends; the offset is only a safety net.
func (w *ReportBatchWorkflow) WaitForAll(ctx context.Context) (*models.NextState, error) {
	return w.WaitForChildren("Done", "SomeFailed", "30 minutes"), nil
}

func (w *ReportBatchWorkflow) SomeFailed(ctx context.Context) (*models.NextState, error) {
	cs := w.ChildrenStatus()
	return &models.NextState{Name: "Done", ActionLog: fmt.Sprintf("%d of %d regions failed: %v", cs.Failed, cs.Total, cs.FailedIDs)}, nil
}

// Example_fanOutAndIn registers a parent that spawns child workflows and waits for all of them. The child
// type (here RegionReportWorkflow, not shown) is an ordinary workflow; it needs no code to wake its parent.
func Example_fanOutAndIn() {
	registry := map[string]func() core.Workflow{
		"ReportBatchWorkflow": func() core.Workflow { return &ReportBatchWorkflow{} },
		// "RegionReportWorkflow": func() core.Workflow { return &RegionReportWorkflow{} },
	}
	app := gopherflow.Setup(registry)

	_, _ = app.StartWorkflow(context.Background(), models.CreateWorkflowRequest{
		ExternalID:    "reports-2026-12",
		ExecutorGroup: "default",
		WorkflowType:  "ReportBatchWorkflow",
		BusinessKey:   "reports-2026-12",
		StateVars:     map[string]string{"regions": "north,south,east"},
		Priority:      "low", // backlog work: may use at most a share of each node's workers
	})
}
