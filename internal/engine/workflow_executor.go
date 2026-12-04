package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"log/slog"
	"reflect"
	"runtime/debug"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	models "github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
	"github.com/google/uuid"
)

// Engine runs a workflow
func RunWorkflow(ctx context.Context, w core.Workflow, r WorkflowRepo, wa WorkflowActionRepo, executorID int64, workerID string, stats *StatsCollector) {

	// Registered before the recover handler so it runs last: the run is counted
	// as finished exactly once on every exit path, including a recovered panic.
	stats.RunStarted()
	defer stats.RunFinished()

	defer func() {
		if rec := recover(); rec != nil {
			stats.Error()
			slog.ErrorContext(ctx, "Panic in RunWorkflow", "error", rec, "stack", string(debug.Stack()))
			_, _ = wa.Save(&domain.WorkflowAction{
				WorkflowID:     w.GetWorkflowData().ID,
				ExecutorID:     executorID,
				ExecutionCount: w.GetWorkflowData().ExecutionCount,
				Type:           "ERROR",
				Name:           "PANIC",
				Text:           fmt.Sprintf("Panic recovered: %v", rec),
				DateTime:       time.Now(),
			})
			_ = r.UpdateWorkflowStatus(w.GetWorkflowData().ID, "ERROR")
			wakeParentOnEnd(ctx, w, r, wa, executorID, "ERROR")
		}
	}()

	slog.InfoContext(ctx, "Running workflow", "workflow_id", w.GetWorkflowData().ID, "worker_id", workerID)

	var startChildren []domain.Workflow // children as loaded at the start of this run
	createdChildren := false            // this run spawned children
	completed := false                  // the workflow reached an end state in this run
	parentWoken := false                // a state of this run returned WakeParent
	if w.GetWorkflowData().ID > 0 {
		children, err := r.GetChildrenByParentID(w.GetWorkflowData().ID, false)
		if err != nil {
			slog.WarnContext(ctx, "Failed to load child workflows", "error", err, "workflow_id", w.GetWorkflowData().ID)
		} else if children != nil && len(*children) > 0 {
			startChildren = *children
			// Set children on the workflow instance if it supports it
			if setter, ok := w.(interface{ SetChildWorkflows([]domain.Workflow) }); ok {
				setter.SetChildWorkflows(*children)
				slog.InfoContext(ctx, "Loaded child workflows", "count", len(*children), "workflow_id", w.GetWorkflowData().ID)
			}
		}
	}

	err := r.UpdateWorkflowStatus(w.GetWorkflowData().ID, "EXECUTING")
	_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount, Type: "EXECUTING", Name: "EXECUTING", Text: "EXECUTING", DateTime: time.Now()})

	if err != nil {
		slog.ErrorContext(ctx, "Error updating workflow status", "error", err, "worker_id", workerID)
		return
	}

	if err := deliverSignals(ctx, w, r, wa, executorID); err != nil {
		slog.ErrorContext(ctx, "Error delivering signals", "error", err, "worker_id", workerID)
		return
	}

	stateMap := w.StateTransitions()

	//the database determines where we are and start at
	currentState := w.GetWorkflowData().State

	//if no current state then set to the initial state
	if currentState == "" {
		currentState = w.InitialState()
		w.GetWorkflowData().State = currentState
	}

	//if we are on the starting state then update the starting time
	if currentState == w.InitialState() {
		err := r.UpdateWorkflowStartingTime(w.GetWorkflowData().ID)
		_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount, Type: "STARTING", Name: "EXECUTING", Text: "Starting Workflow", DateTime: time.Now()})
		if err != nil {
			slog.ErrorContext(ctx, "Error updating workflow starting time", "error", err, "worker_id", workerID)
			return
		}
	}

	val := reflect.ValueOf(w)

	for {

		isEndState := false
		for _, state := range w.GetAllStates() {
			if state.Name == currentState && (state.StateType == models.StateEnd ||
				state.StateType == models.StateManual ||
				state.StateType == models.StateError) {
				isEndState = true
				break
			}
		}
		if isEndState {
			if processWorflowCompleted(ctx, w, r, wa, executorID, workerID, currentState) {
				return
			}
			completed = true
			if !parentWoken { // a state of this run already woke it
				wakeParentOnEnd(ctx, w, r, wa, executorID, "FINISHED")
			}
			break
		}

		method := val.MethodByName(currentState)
		if !method.IsValid() {
			panic(fmt.Sprintf("method %s not found", currentState))
		}

		// Call the method and get the next state
		results := method.Call([]reflect.Value{reflect.ValueOf(ctx)})
		if len(results) != 2 || (!results[0].Type().AssignableTo(reflect.TypeOf(models.NextState{})) && !results[0].Type().AssignableTo(reflect.TypeOf(&models.NextState{}))) {
			panic(fmt.Sprintf("method %s should return (NextState or *NextState, error)", currentState))
		}

		var ns *models.NextState
		if results[0].Kind() == reflect.Pointer {
			if val, ok := results[0].Interface().(*models.NextState); ok {
				ns = val
			}
		} else if results[0].Kind() == reflect.Struct {
			if val, ok := results[0].Interface().(models.NextState); ok {
				ns = &val
			}
		}

		// Second return value = error. It is checked before the NextState, so a
		// state may return (nil, err) and still be retried.
		var callErr error
		if !results[1].IsNil() {
			callErr = results[1].Interface().(error)
		}
		if callErr != nil {
			processStateExecutionError(ctx, w, r, wa, executorID, workerID, currentState, callErr, stats)
			return
		}

		if ns == nil {
			panic(fmt.Sprintf("method %s did not return a NextState as first value", currentState))
		}

		nextState := ns.Name
		// Validate if the transition is allowed (one-to-many)
		allowedList, ok := stateMap[currentState]
		if !ok {
			_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "ERROR", Name: "Invalid Transition", Text: "no transitions defined for current state", DateTime: time.Now()})
			panic(fmt.Sprintf("invalid state transition from %s to %s (no transitions)", currentState, nextState))
		}
		valid := false
		for _, t := range allowedList {
			if t == nextState {
				valid = true
				break
			}
		}
		if !valid {
			_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "ERROR", Name: "Invalid Transition", Text: "transition is not allowed", DateTime: time.Now()})
			panic(fmt.Sprintf("invalid state transition from %s to %s", currentState, nextState))
		}
		// An offset nobody can read is a bug in the workflow: stop here, before the state changes,
		// rather than schedule the next run at a time the author did not mean.
		if ns.NextExecutionOffset != "" {
			if _, err := repository.ParsePostgresInterval(ns.NextExecutionOffset); err != nil {
				_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "ERROR", Name: currentState, Text: fmt.Sprintf("invalid NextExecutionOffset %q: %v", ns.NextExecutionOffset, err), DateTime: time.Now()})
				panic(fmt.Sprintf("invalid NextExecutionOffset %q from state %s: %v", ns.NextExecutionOffset, currentState, err))
			}
		}

		slog.InfoContext(ctx, "Transitioning state", "from", currentState, "to", nextState, "worker_id", workerID)
		_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "TRANSITION", Name: currentState, Text: "From " + currentState + " to " + nextState, DateTime: time.Now()})

		currentState = nextState
		w.GetWorkflowData().State = currentState

		slog.InfoContext(ctx, "Updating workflow state", "workflow_id", w.GetWorkflowData().ID, "state", currentState, "worker_id", workerID)
		//this also resets the retry count
		err := r.UpdateState(w.GetWorkflowData().ID, currentState)
		if err != nil {
			return
		}

		if compareAndSaveWorkflowStateVars(ctx, w, r, workerID) {
			return
		}

		if ns.ActionLog != "" {
			_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "LOG", Name: currentState, Text: ns.ActionLog, DateTime: time.Now()})
		}

		//wake up parent if set
		if ns.WakeParent {
			if w.GetWorkflowData().ParentWorkflowID.Valid {
				slog.InfoContext(ctx, "Waking up parent workflow", "workflow_id", w.GetWorkflowData().ID, "worker_id", workerID)
				_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ParentWorkflowID.Int64, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount, Type: "CHILD_WAKE", Name: currentState, Text: "Child Initiated Wake", DateTime: time.Now()})
				parentWoken = true
				err := r.WakeParentWorkflow(w.GetWorkflowData().ParentWorkflowID.Int64)
				if err != nil {
					slog.ErrorContext(ctx, "Error waking up parent workflow", "error", err, "worker_id", workerID)
				}
			}
		}

		// Process any child workflow requests
		childWorkflows := ns.ChildWorkflows
		if len(childWorkflows) > 0 {
			createdChildren = true
			slog.InfoContext(ctx, "Processing child workflow requests", "workflow_id", w.GetWorkflowData().ID, "count", len(childWorkflows), "worker_id", workerID)
			for _, childReq := range childWorkflows {

				//if the externalId is not set then set to a uuid
				if childReq.ExternalId == "" {
					uuid, _ := uuid.NewUUID()
					childReq.ExternalId = uuid.String()
				}

				if childReq.InitialState != "" {
					slog.WarnContext(ctx, "ChildWorkflowRequest.InitialState is not supported yet and is ignored; the child starts at its type's initial state",
						"parent_id", w.GetWorkflowData().ID, "type", childReq.WorkflowType, "requested_state", childReq.InitialState)
				}
				slog.InfoContext(ctx, "Creating child workflow",
					"parent_id", w.GetWorkflowData().ID,
					"type", childReq.WorkflowType,
					"initial_state", childReq.InitialState,
					"worker_id", workerID)

				// Convert state variables to JSON
				stateVarsJSON := "{}"
				if len(childReq.StateVariables) > 0 {
					stateVarsBytes, err := json.Marshal(childReq.StateVariables)
					if err != nil {
						slog.ErrorContext(ctx, "Error marshaling child workflow state variables", "error", err)
					} else {
						stateVarsJSON = string(stateVarsBytes)
					}
				}

				// Create child workflow directly using Save
				childWf := &domain.Workflow{
					Status:           "NEW",
					ExecutionCount:   0,
					RetryCount:       0,
					Created:          time.Now(),
					Modified:         time.Now(),
					NextActivation:   sql.NullTime{Time: time.Now(), Valid: true},
					ExecutorGroup:    w.GetWorkflowData().ExecutorGroup, // the parent's group and priority, not this node's
					Priority:         w.GetWorkflowData().Priority,
					ExternalID:       childReq.ExternalId,
					WorkflowType:     childReq.WorkflowType,
					BusinessKey:      childReq.BusinessKey,
					StateVars:        sql.NullString{String: stateVarsJSON, Valid: stateVarsJSON != ""},
					ParentWorkflowID: sql.NullInt64{Int64: w.GetWorkflowData().ID, Valid: true},
				}

				childID, err := r.Save(childWf)
				if err != nil {
					slog.ErrorContext(ctx, "Error creating child workflow", "error", err)
					continue
				}

				child, err := r.FindByID(childID)

				if err != nil {
					slog.ErrorContext(ctx, "Error creating child workflow", "error", err)
					continue
				}

				_, _ = wa.Save(&domain.WorkflowAction{
					WorkflowID:     w.GetWorkflowData().ID,
					ExecutorID:     executorID,
					ExecutionCount: w.GetWorkflowData().RetryCount,
					Type:           "CHILD_CREATED",
					Name:           currentState,
					Text:           fmt.Sprintf("Created child workflow ID %d of type %s", child.ID, childReq.WorkflowType),
					DateTime:       time.Now(),
				})
			}
		}

		if len(childWorkflows) > 0 {
			// A later state of this run (say one that calls WaitForChildren) must see the new children,
			// not the list loaded at the start of the run.
			loadChildren(ctx, w, r)
		}

		nextExecution := ns.NextExecution
		// if the next execution is a valid date and time in the future then set it and break processing
		if !nextExecution.IsZero() {
			//if nextExecution.After(time.Now()) { // no need, if its in the past it will just run on the next pick up
			slog.InfoContext(ctx, "Setting next activation (specific)", "workflow_id", w.GetWorkflowData().ID, "next_activation", nextExecution, "worker_id", workerID)
			if err := r.UpdateNextActivationSpecific(w.GetWorkflowData().ID, nextExecution); err != nil {
				slog.ErrorContext(ctx, "Error updating next activation", "error", err, "worker_id", workerID)
				return
			}
			_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "SCHEDULE_ACTIVATION", Name: currentState, Text: nextExecution.Format("2006-01-02 15:04:05 -0700 MST"), DateTime: time.Now()})
			break
			//}
		}
		nextExecutionOffset := ns.NextExecutionOffset
		if nextExecutionOffset != "" {
			slog.InfoContext(ctx, "Setting next activation (offset)", "workflow_id", w.GetWorkflowData().ID, "offset", nextExecutionOffset, "worker_id", workerID)
			if err := r.UpdateNextActivationOffset(w.GetWorkflowData().ID, nextExecutionOffset); err != nil {
				slog.ErrorContext(ctx, "Error updating next activation", "error", err, "worker_id", workerID)
				return
			}
			_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "SCHEDULE_ACTIVATION", Name: currentState, Text: nextExecutionOffset, DateTime: time.Now()})
			break
		}

	}

	if !completed && (len(startChildren) > 0 || createdChildren) {
		wakeSelfIfChildEnded(ctx, w, r, wa, executorID, startChildren)
	}

	_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().RetryCount, Type: "FINISHED", Name: currentState, Text: "FINISHED", DateTime: time.Now()})
	//clear out the executor id for another to possibly pick up the workflow
	err = r.ClearExecutorId(w.GetWorkflowData().ID)
	if err != nil {
		slog.ErrorContext(ctx, "Error clearing executor id", "error", err, "worker_id", workerID)
		return
	}
	// A signal sent while this run held the workflow did not wake it; do it now (this reopens a workflow
	// the run has just finished).
	wakeForSignals(ctx, w, r)
	slog.InfoContext(ctx, "Workflow finished", "worker_id", workerID)

}

func processWorflowCompleted(ctx context.Context, w core.Workflow, r WorkflowRepo, wa WorkflowActionRepo, executorID int64, workerID string, currentState string) bool {
	slog.InfoContext(ctx, "Workflow completed", "worker_id", workerID)
	err := r.UpdateWorkflowStatus(w.GetWorkflowData().ID, "FINISHED")
	_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount, Type: "END", Name: currentState, Text: "workflow complete", DateTime: time.Now()})
	if err != nil {
		slog.ErrorContext(ctx, "Error updating workflow status", "error", err, "worker_id", workerID)
		return true
	}
	return false
}

// wakeParentOnEnd wakes the parent of a workflow that has just ended (FINISHED, FAILED or ERROR), so a parent
// waiting on its children runs now instead of at its next recheck.
func wakeParentOnEnd(ctx context.Context, w core.Workflow, r WorkflowRepo, wa WorkflowActionRepo, executorID int64, status string) {
	parent := w.GetWorkflowData().ParentWorkflowID
	if !parent.Valid {
		return
	}
	_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: parent.Int64, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount,
		Type: "CHILD_WAKE", Name: status, Text: fmt.Sprintf("Child %d ended %s", w.GetWorkflowData().ID, status), DateTime: time.Now()})
	if err := r.WakeParentWorkflow(parent.Int64); err != nil {
		slog.ErrorContext(ctx, "Error waking parent workflow", "error", err, "parent_id", parent.Int64)
	}
}

// wakeSelfIfChildEnded runs at the end of a run that did not finish the workflow. A child that ended during
// the run could not wake this workflow (a wake only reaches an IN_PROGRESS parent), so compare the children
// now with those loaded at the start and wake this workflow if more of them have ended.
func wakeSelfIfChildEnded(ctx context.Context, w core.Workflow, r WorkflowRepo, wa WorkflowActionRepo, executorID int64, startChildren []domain.Workflow) {
	id := w.GetWorkflowData().ID
	children, err := r.GetChildrenByParentID(id, false)
	if err != nil || children == nil {
		return
	}
	endedBefore := 0
	for _, c := range startChildren {
		if models.ChildEnded(c.Status) {
			endedBefore++
		}
	}
	endedNow := 0
	for _, c := range *children {
		if models.ChildEnded(c.Status) {
			endedNow++
		}
	}
	if endedNow <= endedBefore {
		return
	}
	_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: id, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount,
		Type: "CHILD_WAKE", Name: w.GetWorkflowData().State, Text: "A child ended during this run", DateTime: time.Now()})
	if err := r.WakeParentWorkflow(id); err != nil {
		slog.ErrorContext(ctx, "Error waking workflow after a child ended", "error", err, "workflow_id", id)
	}
}

func processStateExecutionError(ctx context.Context, w core.Workflow, r WorkflowRepo, wa WorkflowActionRepo, executorID int64, workerID string, currentState string, callErr error, stats *StatsCollector) {
	stats.Error()
	slog.ErrorContext(ctx, "Error executing state method", "state", currentState, "error", callErr, "worker_id", workerID)
	_, _ = wa.Save(&domain.WorkflowAction{
		WorkflowID:     w.GetWorkflowData().ID,
		ExecutorID:     executorID,
		ExecutionCount: w.GetWorkflowData().ExecutionCount,
		Type:           "ERROR",
		Name:           currentState,
		Text:           callErr.Error(),
		DateTime:       time.Now(),
	})
	//increment workflow retry counter
	if w.GetWorkflowData().RetryCount > w.GetRetryConfig().MaxRetryCount {
		slog.ErrorContext(ctx, "Max retry count reached", "worker_id", workerID)
		_ = r.UpdateWorkflowStatus(w.GetWorkflowData().ID, "FAILED")
		_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount,
			Type: "FAILED", Name: currentState, Text: fmt.Sprintf("Max retry count reached for workflow id:%d count :%d", w.GetWorkflowData().ID, w.GetWorkflowData().RetryCount), DateTime: time.Now()})
		wakeParentOnEnd(ctx, w, r, wa, executorID, "FAILED")
		// Release the row so a signal can reopen it, then check for one sent during this run.
		if err := r.ClearExecutorId(w.GetWorkflowData().ID); err != nil {
			slog.ErrorContext(ctx, "Error clearing executor id", "error", err, "worker_id", workerID)
			return
		}
		wakeForSignals(ctx, w, r)
		return
	}

	if compareAndSaveWorkflowStateVars(ctx, w, r, workerID) {
		return
	}

	config := w.GetRetryConfig()
	nextActivation := time.Now().Add(config.SlidingInterval(w.GetWorkflowData().RetryCount))
	err := r.IncrementRetryCounterAndSetNextActivation(w.GetWorkflowData().ID, nextActivation)
	if err != nil {
		slog.ErrorContext(ctx, "Error incrementing retry count", "error", err, "worker_id", workerID)
		return
	}
	_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: w.GetWorkflowData().ID, ExecutorID: executorID, ExecutionCount: w.GetWorkflowData().ExecutionCount,
		Type: "RETRY", Name: currentState, Text: fmt.Sprintf("Retry at  :%s", nextActivation), DateTime: time.Now()})
	stats.Retry()
}

func compareAndSaveWorkflowStateVars(ctx context.Context, w core.Workflow, r WorkflowRepo, workerID string) bool {
	jsonString, _ := json.Marshal(w.GetStateVariables())

	if string(jsonString) != w.GetWorkflowData().StateVars.String {
		slog.InfoContext(ctx, "Updating workflow variables", "workflow_id", w.GetWorkflowData().ID, "state_vars", string(jsonString), "worker_id", workerID)
		err2 := r.SaveWorkflowVariables(w.GetWorkflowData().ID, string(jsonString))
		if err2 != nil {
			slog.ErrorContext(ctx, "Error saving workflow variables", "error", err2, "worker_id", workerID)
			return true
		}
	} else {
		slog.InfoContext(ctx, "Workflow variables unchanged", "worker_id", workerID)
	}
	return false
}

// loadChildren replaces the workflow's child list with the children now stored, when the workflow keeps one.
func loadChildren(ctx context.Context, w core.Workflow, r WorkflowRepo) {
	setter, ok := w.(interface{ SetChildWorkflows([]domain.Workflow) })
	if !ok {
		return
	}
	children, err := r.GetChildrenByParentID(w.GetWorkflowData().ID, false)
	if err != nil || children == nil {
		slog.WarnContext(ctx, "Failed to reload child workflows", "error", err, "workflow_id", w.GetWorkflowData().ID)
		return
	}
	setter.SetChildWorkflows(*children)
}

// wakeForSignals makes the workflow due now if signals arrived while this run held it.
func wakeForSignals(ctx context.Context, w core.Workflow, r WorkflowRepo) {
	if err := r.WakeIfSignalled(w.GetWorkflowData().ID); err != nil {
		slog.ErrorContext(ctx, "Error waking workflow for pending signals", "error", err, "workflow_id", w.GetWorkflowData().ID)
	}
}
