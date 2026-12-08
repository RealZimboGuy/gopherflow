package web

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// The details box groups the fields and shows what the old table left out: type, executor group, retries
// against the type's maximum, the state's type and who created the workflow.
func TestDetailsHeaderShowsGroupedFields(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-header")
	if err := tw.Workflow.SaveWorkflowVariables(id, `{"createdBy":"lee"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.DB.Exec(`UPDATE workflow SET retry_count = 2, executor_group = 'billing', status = 'IN_PROGRESS' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	body := tw.getDetails(id).Body.String()
	for _, want := range []string{
		"Overview", "Identity", "Execution", "Times",
		`data-field="type">DemoWorkflow`,
		`data-field="group">billing`,
		`data-field="retries"`, "2 / 3",
		`data-field="state-type">Start`,
		`data-field="created-by">lee`,
		"not held by a node",
		"Next activation",
		`data-status="IN_PROGRESS"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("details box missing %q", want)
		}
	}
	if strings.Contains(body, "Executions") {
		t.Error("Executions shown, but the engine does not count runs")
	}
	if strings.Contains(body, ">NextActivation<") {
		t.Error("old label NextActivation still shown")
	}
}

// Children are summarised by outcome and linked, coloured by status.
func TestDetailsHeaderSummarisesChildren(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	parent := tw.seedWorkflow(t, "ext-family")
	for i, status := range []string{"FINISHED", "FAILED", "IN_PROGRESS"} {
		child, err := tw.Workflow.Save(&domain.Workflow{Status: "NEW", ExecutorGroup: "default", WorkflowType: "DemoWorkflow",
			ExternalID: "ext-family-" + status, BusinessKey: "bk", State: "Init",
			ParentWorkflowID: sql.NullInt64{Int64: parent, Valid: true}, NextActivation: sql.NullTime{Time: time.Now().UTC(), Valid: true}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tw.DB.Exec(`UPDATE workflow SET status = ? WHERE id = ?`, status, child); err != nil {
			t.Fatal(err)
		}
		_ = i
	}
	body := tw.getDetails(parent).Body.String()
	for _, want := range []string{"3 children", "1 finished", "1 failed", "1 active", `data-child-status="FAILED"`} {
		if !strings.Contains(body, want) {
			t.Errorf("children summary missing %q", want)
		}
	}
}

// The Actions and StateVars tables use the same text size as the rest of the page.
func TestDetailsTablesUseSmallText(t *testing.T) {
	tw := newTestWeb(t)
	tw.seedDefinition(t, "DemoWorkflow")
	id := tw.seedWorkflow(t, "ext-text-size")
	if _, err := tw.Actions.Save(&domain.WorkflowAction{WorkflowID: id, ExecutorID: 1, Type: "LOG", Name: "n", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Workflow.SaveWorkflowVariables(id, `{"k":"v"}`); err != nil {
		t.Fatal(err)
	}
	body := tw.getDetails(id).Body.String()
	if n := strings.Count(body, `<table class="min-w-full bg-white border border-gray-200 text-sm">`); n != 2 {
		t.Errorf("tables with text-sm = %d, want 2 (Actions and StateVars)", n)
	}
}
