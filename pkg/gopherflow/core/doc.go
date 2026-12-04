// Package core defines the contract a workflow must satisfy.
//
// Implement [Workflow] to define a workflow, embedding [BaseWorkflow] for its
// state variables and child-workflow helpers. Each state is a method on the
// type, named after the state, with the signature:
//
//	func (w *MyWorkflow) MyState(ctx context.Context) (*models.NextState, error)
//
// A method may also return models.NextState by value. States of type End,
// Manual or Error need no method: reaching one ends the workflow.
//
// # How a run proceeds
//
// A node claims a due workflow and calls the method for its current state.
// After each state the engine checks the returned state against
// StateTransitions, saves the new state and the state variables, writes the
// action history, and then:
//
//   - with NextExecution or NextExecutionOffset set, ends the run; the workflow
//     runs again at that time;
//   - otherwise calls the next state's method straight away, in the same run.
//
// So a chain of states runs in one go until one of them asks to wait or the
// workflow ends.
//
// # Rules for state methods
//
//   - A state may run more than once for one transition: it is retried after
//     an error, and a node that dies part-way leaves it to be run again
//     elsewhere. Make its side effects idempotent, for example by passing the
//     workflow's ExternalID or ID as an idempotency key to the systems it
//     calls.
//   - Do not sleep or poll inside a state. Return the current state with a
//     NextExecutionOffset, which frees the worker. Returning the current state
//     with no delay runs it again at once.
//   - Return an error for a failure worth retrying. The state is retried with
//     the back-off in [Workflow.GetRetryConfig]; once the retries are used up
//     the workflow is FAILED. Changes to StateVariables made by a state that
//     returns an error are not saved.
//   - For a failure that retrying will not fix, move to a state of your own
//     that handles it (often of type Error, which ends the workflow) instead
//     of returning an error.
//   - Do not panic. A panic puts the workflow in ERROR, which only a manual
//     state change undoes.
//   - State variables are strings. Use package workflow_helpers to store a
//     struct as JSON.
//   - Keep a workflow's own data in StateVariables. Fields on the struct are
//     not saved. The engine calls the registry function for every run, so it
//     must return a new value each time; put shared dependencies (clients,
//     configuration) in it, not per-workflow data.
//   - The context passed to a state is not cancelled when the node shuts
//     down, so the state can finish. Use your own timeouts for calls that may
//     hang. Log with slog's Context functions (slog.InfoContext) so each line
//     carries the workflow and worker ids.
package core
