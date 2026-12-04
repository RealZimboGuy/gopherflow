// Package gopherflow is a durable workflow engine with a built-in web console.
//
// Workflows are ordinary Go types whose states are methods. Every state
// transition is persisted, so workflows survive restarts and resume where they
// stopped. The engine, the REST API and the console all run inside your own
// binary; the only infrastructure required is a Postgres, MySQL or SQLite
// database.
//
// A minimal application registers its workflow types and runs the app:
//
//	registry := map[string]func() core.Workflow{
//		"GetIpWorkflow": func() core.Workflow { return &workflows.GetIpWorkflow{} },
//	}
//	app := gopherflow.Setup(registry)
//	if err := app.Run(ctx); err != nil {
//		slog.Error("Engine exited with error", "error", err)
//	}
//
// The database is selected with the GFLOW_DATABASE_TYPE environment variable
// (POSTGRES, MYSQL or SQLLITE); schema migrations run automatically on start.
//
// Package core describes how to write a workflow type, and package models holds
// what its states return. The examples in this package show the common patterns
// as compiled code.
//
// # Which tool for which job
//
// Most needs are covered by an existing feature. Check this list before adding
// your own machinery or asking for a new option:
//
//   - Start a workflow exactly once for a business event: [App.StartWorkflow]
//     with an ExternalID. A second call with the same ExternalID returns the
//     existing workflow's id and creates nothing.
//   - Run a state later, or wait for a while: return
//     models.NextState.NextExecutionOffset (such as "10 minutes") or
//     NextExecution. Never sleep inside a state.
//   - Wait for something outside the workflow (an approval, a webhook, a
//     callback): a state that checks a state variable and, when it is not set
//     yet, returns itself with a long offset as a safety net. Deliver the data
//     with [App.Signal] or [App.SignalByExternalID]. The signal wakes the
//     workflow at once and merges its payload into the state variables before
//     the state runs.
//   - React to an event after the workflow has finished (a refund after a
//     payment, a correction after a booking): signal it with a State. A signal
//     reopens a FINISHED or FAILED workflow and moves it to that state. No
//     special reopen code is needed in the workflow.
//   - Block a caller until a workflow reaches a state: [App.WaitForState],
//     bounded by a context deadline.
//   - Fan out and in: return models.NextState.ChildWorkflows (see
//     [CreateChildWorkflowRequest]) and wait in a state that returns
//     core.BaseWorkflow.WaitForChildren.
//   - Work through a backlog without slowing normal work: create it with
//     models.CreateWorkflowRequest.Priority "low".
//   - Repair a stuck or failed workflow by hand: [App.ChangeState], with
//     FromStates to guard against a concurrent move. ChangeState is an
//     operator's tool; use Signal to hand a workflow data in normal operation.
//   - Read a workflow's status and variables: [App.GetWorkflow] or
//     [App.GetWorkflowByExternalID].
//
// # Statuses
//
// A workflow is NEW when created and IN_PROGRESS while it moves between states
// or waits for its next activation. SCHEDULED and EXECUTING mean a node has
// claimed it or is running it. It comes to rest in one of three statuses:
//
//   - FINISHED: it reached a state of type End, Manual or Error.
//   - FAILED: a state kept returning an error until the retry count passed
//     models.RetryConfig.MaxRetryCount. Earlier errors were retried with a
//     back-off.
//   - ERROR: the run panicked, the state has no method, the method has the
//     wrong signature, the state returned a transition StateTransitions does
//     not allow, or NextExecutionOffset could not be read. It is not retried.
//
// A signal reopens FINISHED and FAILED workflows; for an ERROR workflow it
// returns [ErrWorkflowEnded]. [App.ChangeState] reopens all three. An archived
// workflow must be restored with [App.Restore] before either works.
//
// Every operation on [App] is also available over the REST API under /api,
// with the same rules and errors.
package gopherflow
