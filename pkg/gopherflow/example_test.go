package gopherflow_test

import (
	"context"
	"errors"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// app is the *gopherflow.App returned by gopherflow.Setup.
var app *gopherflow.App

func ExampleApp_StartWorkflow() {
	ctx := context.Background()
	// Calling this twice with the same ExternalID starts one workflow; the second call returns its id.
	id, err := app.StartWorkflow(ctx, models.CreateWorkflowRequest{
		ExternalID:           "invoice-5521",
		ExecutorGroup:        "default",
		WorkflowType:         "InvoiceWorkflow",
		BusinessKey:          "customer-77",
		StateVars:            map[string]string{"invoice": "5521"},
		NextActivationOffset: "5 minutes", // optional: start later
	})
	var invalid *gopherflow.InvalidCreateError
	switch {
	case errors.As(err, &invalid):
		// a missing field, an unknown workflow type, an unreadable offset or priority: fix the request
	case err != nil:
		// the database: worth retrying
	}
	_ = id
}

// A signal to a FINISHED or FAILED workflow reopens it. Here a finished order gets a cancellation; the
// workflow moves to its Cancel state and carries on from there.
func ExampleApp_Signal_reopen() {
	ctx := context.Background()
	_, err := app.SignalByExternalID(ctx, "order-1234", models.SignalRequest{
		Name:    "cancel",
		State:   "Cancel",
		Payload: map[string]string{"reason": "customer request"},
	})
	switch {
	case errors.Is(err, gopherflow.ErrWorkflowNotFound):
		// no live workflow: it may have been archived; restore it with app.Restore first
	case errors.Is(err, gopherflow.ErrWorkflowEnded):
		// the workflow is in ERROR (it panicked); an operator must repair it with ChangeState
	case err != nil:
		var invalid *gopherflow.InvalidSignalError
		if errors.As(err, &invalid) {
			// no name, or a state the workflow does not have
		}
	}
}

func ExampleApp_WaitForState() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	wf, err := app.WaitForState(ctx, 42, []string{"Shipped", "Cancelled"}, 500*time.Millisecond)
	if errors.Is(err, context.DeadlineExceeded) {
		// still not there: report "accepted" and let the caller check later
		return
	}
	_ = wf.StateVars["trackingNumber"]
}

// ChangeState is the operator's repair tool. FromStates makes it a no-op error if the workflow has already
// moved on.
func ExampleApp_ChangeState() {
	ctx := context.Background()
	_, err := app.ChangeState(ctx, 42, models.ChangeStateRequest{
		State:      "Ship",
		FromStates: []string{"AwaitStock"},
		StateVars:  map[string]string{"stockOverride": "ops"},
	})
	switch {
	case errors.Is(err, gopherflow.ErrWorkflowRunning), errors.Is(err, gopherflow.ErrWorkflowBusy):
		// it is running or just changed: try again shortly
	case err != nil:
		// *gopherflow.InvalidRequestError: unknown state, or no longer in AwaitStock
	}
}
