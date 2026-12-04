package gopherflow

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

func TestChangeState(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	id := startLookup(t, app, "cs-1")

	wf, err := app.ChangeState(ctx, id, models.ChangeStateRequest{State: "Done", StateVars: map[string]string{"note": "manual"}})
	if err != nil {
		t.Fatalf("ChangeState: %v", err)
	}
	if wf.State != "Done" || wf.Status != "IN_PROGRESS" || wf.StateVars["note"] != "manual" || wf.StateVars["customer"] != "42" {
		t.Errorf("after ChangeState: %+v", wf)
	}
	actions, err := app.GetActions(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	logged := false
	for _, a := range actions {
		logged = logged || (a.Type == "LOG" && strings.Contains(a.Text, "changed state to Done"))
	}
	if !logged {
		t.Errorf("no LOG action for the state change: %+v", actions)
	}

	if wf, err := app.ChangeStateByExternalID(ctx, "cs-1", models.ChangeStateRequest{State: "Init"}); err != nil || wf.State != "Init" {
		t.Errorf("ChangeStateByExternalID = %+v, %v", wf, err)
	}
	if _, err := app.ChangeStateByExternalID(ctx, "nope", models.ChangeStateRequest{State: "Init"}); !errors.Is(err, ErrWorkflowNotFound) {
		t.Errorf("unknown external id: err = %v, want ErrWorkflowNotFound", err)
	}

	var invalid *InvalidRequestError
	if _, err := app.ChangeState(ctx, id, models.ChangeStateRequest{State: "NoSuchState"}); !errors.As(err, &invalid) {
		t.Errorf("unknown state: err = %v, want *InvalidRequestError", err)
	}
	if _, err := app.ChangeState(ctx, id, models.ChangeStateRequest{State: "Init", FromStates: []string{"Done"}}); !errors.As(err, &invalid) {
		t.Errorf("from-state mismatch: err = %v, want *InvalidRequestError", err)
	}
	if _, err := app.ChangeState(ctx, 999999, models.ChangeStateRequest{State: "Done"}); !errors.Is(err, ErrWorkflowNotFound) {
		t.Errorf("unknown workflow: err = %v, want ErrWorkflowNotFound", err)
	}
	if _, err := app.DB.Exec(`UPDATE workflow SET status = 'EXECUTING' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ChangeState(ctx, id, models.ChangeStateRequest{State: "Init"}); !errors.Is(err, ErrWorkflowRunning) {
		t.Errorf("running workflow: err = %v, want ErrWorkflowRunning", err)
	}
}

func TestSetStateVariables(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	id := startLookup(t, app, "sv-1")
	if err := app.SetStateVariables(ctx, id, map[string]string{"a": "1", "customer": "43"}); err != nil {
		t.Fatalf("SetStateVariables: %v", err)
	}
	wf, _ := app.GetWorkflow(ctx, id)
	if wf.StateVars["a"] != "1" || wf.StateVars["customer"] != "43" {
		t.Errorf("state vars = %v", wf.StateVars)
	}
	var invalid *InvalidRequestError
	if err := app.SetStateVariables(ctx, id, map[string]string{" ": "x"}); !errors.As(err, &invalid) {
		t.Errorf("blank key: err = %v, want *InvalidRequestError", err)
	}
}

func TestWaitForState(t *testing.T) {
	app := newLookupApp(t)
	id := startLookup(t, app, "wait-1")
	wf, err := app.WaitForState(context.Background(), id, []string{"Init"}, 50*time.Millisecond)
	if err != nil || wf.State != "Init" {
		t.Fatalf("WaitForState(Init) = %+v, %v", wf, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := app.WaitForState(ctx, id, []string{"Done"}, 50*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("WaitForState(Done) err = %v, want context.DeadlineExceeded (no engine is running)", err)
	}
}

func TestRestoreWorkflow(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	id := startLookup(t, app, "restore-1")
	old := time.Now().Add(-90 * 24 * time.Hour).UTC().Format("2006-01-02 15:04:05.000")
	if _, err := app.DB.Exec(`UPDATE workflow SET status = 'FINISHED', modified = ? WHERE id = ?`, old, id); err != nil {
		t.Fatal(err)
	}
	if n, err := app.Repos.Archive.ArchiveBatch("default", time.Now().Add(-30*24*time.Hour), 10); err != nil || n != 1 {
		t.Fatalf("ArchiveBatch = %d, %v", n, err)
	}
	wf, err := app.Restore(ctx, id)
	if err != nil || wf.ID != id || wf.Archived {
		t.Fatalf("Restore = %+v, %v; want the live workflow", wf, err)
	}
	if _, err := app.Restore(ctx, id); !errors.Is(err, ErrWorkflowNotFound) {
		t.Errorf("second Restore: err = %v, want ErrWorkflowNotFound", err)
	}
}

func TestSearchDefinitionsExecutors(t *testing.T) {
	app := newLookupApp(t)
	ctx := context.Background()
	startLookup(t, app, "search-1")
	res, err := app.SearchWorkflows(ctx, models.SearchWorkflowRequest{ExternalID: "search-1"})
	if err != nil || res.Results != 1 || res.Workflows[0].ExternalID != "search-1" {
		t.Fatalf("SearchWorkflows = %+v, %v", res, err)
	}
	var invalid *InvalidRequestError
	if _, err := app.SearchWorkflows(ctx, models.SearchWorkflowRequest{Limit: 1001}); !errors.As(err, &invalid) {
		t.Errorf("limit 1001: err = %v, want *InvalidRequestError", err)
	}
	if _, err := app.ListDefinitions(ctx); err != nil {
		t.Errorf("ListDefinitions: %v", err)
	}
	if _, err := app.ListExecutors(ctx); err != nil {
		t.Errorf("ListExecutors: %v", err)
	}
}
