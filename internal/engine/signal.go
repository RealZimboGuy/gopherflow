package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// LastSignalVar is the state variable that holds the name of the last signal delivered.
const LastSignalVar = "lastSignal"

// ErrWorkflowNotFound is returned by SendSignal for an id that is not a live workflow.
var ErrWorkflowNotFound = errors.New("workflow not found")

// ErrWorkflowEnded is returned by SendSignal for a workflow in ERROR: it crashed and is never run again, so
// nothing would deliver the signal. (FINISHED and FAILED workflows are reopened by a signal.)
var ErrWorkflowEnded = errors.New("workflow is in ERROR")

// InvalidSignalError is a signal request that can never be accepted as sent (no name, unknown state).
type InvalidSignalError struct{ Msg string }

func (e *InvalidSignalError) Error() string { return e.Msg }

// SendSignal stores a signal for a workflow and wakes the engine. The workflow runs again at once when it
// is waiting; when it is running, the signal is delivered as soon as that run ends. A FINISHED or FAILED
// workflow is reopened: it runs again with a fresh retry count, in req.State when that is set (otherwise
// a FINISHED workflow ends again and a FAILED one retries its failed state). What a signal means for an
// ended workflow is up to the workflow's own states.
func (wm *WorkflowManager) SendSignal(ctx context.Context, workflowID int64, req models.SignalRequest) (int64, error) {
	if strings.TrimSpace(req.Name) == "" {
		return 0, &InvalidSignalError{Msg: "name is required"}
	}
	wf, err := wm.WorkflowRepo.FindByID(workflowID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && wf == nil) {
		return 0, ErrWorkflowNotFound
	}
	if err != nil {
		return 0, err
	}
	if wf.Status == "ERROR" {
		return 0, ErrWorkflowEnded
	}
	if req.State != "" {
		// A type this node does not run cannot be checked here; the executor ignores an unknown state.
		if ok, known := wm.stateCheck(wf.WorkflowType, req.State); known && !ok {
			return 0, &InvalidSignalError{Msg: fmt.Sprintf("state %q is not a state of workflow type %s", req.State, wf.WorkflowType)}
		}
	}
	payload := ""
	if len(req.Payload) > 0 {
		b, err := json.Marshal(req.Payload)
		if err != nil {
			return 0, err
		}
		payload = string(b)
	}
	id, err := wm.WorkflowRepo.SaveSignal(&domain.WorkflowSignal{WorkflowID: wf.ID, Name: req.Name, Payload: payload, TargetState: req.State})
	if err != nil {
		return 0, err
	}
	slog.InfoContext(ctx, "Signal stored", "workflow_id", wf.ID, "signal", req.Name, "signal_id", id)
	wm.Wakeup()
	return id, nil
}

func definitionHasState(w core.Workflow, state string) bool {
	for _, s := range w.GetAllStates() {
		if s.Name == state {
			return true
		}
	}
	return false
}

// deliverSignals runs at the start of every run. It merges the payloads of the workflow's pending signals
// into its state variables in the order they were sent, sets lastSignal, moves the workflow to the last
// target state given, logs a SIGNAL action for each and marks them consumed in the same write that stores
// the variables.
func deliverSignals(ctx context.Context, w core.Workflow, r WorkflowRepo, wa WorkflowActionRepo, executorID int64) error {
	data := w.GetWorkflowData()
	signals, err := r.PendingSignals(data.ID)
	if err != nil || len(signals) == 0 {
		return err
	}
	vars := w.GetStateVariables()
	target := ""
	ids := make([]int64, 0, len(signals))
	for _, s := range signals {
		if s.Payload != "" {
			var p map[string]string
			if err := json.Unmarshal([]byte(s.Payload), &p); err != nil {
				slog.WarnContext(ctx, "Ignoring unreadable signal payload", "signal_id", s.ID, "error", err)
			}
			for k, v := range p {
				vars[k] = v
			}
		}
		vars[LastSignalVar] = s.Name
		text := "Signal received"
		if s.TargetState != "" {
			if definitionHasState(w, s.TargetState) {
				target = s.TargetState
				text += ", moving to " + s.TargetState
			} else {
				text += ", ignoring unknown state " + s.TargetState
			}
		}
		// Only the keys go into the history; the values are in the state variables.
		if keys := signalKeys(s.Payload); len(keys) > 0 {
			text += ": keys " + strings.Join(keys, ", ")
		}
		_, _ = wa.Save(&domain.WorkflowAction{WorkflowID: data.ID, ExecutorID: executorID, ExecutionCount: data.ExecutionCount,
			Type: "SIGNAL", Name: s.Name, Text: text, DateTime: time.Now()})
		ids = append(ids, s.ID)
	}
	b, err := json.Marshal(vars)
	if err != nil {
		return err
	}
	if err := r.ConsumeSignals(data.ID, string(b), target, ids); err != nil {
		return err
	}
	data.StateVars = sql.NullString{String: string(b), Valid: true}
	if target != "" {
		data.State = target
		data.RetryCount = 0
	}
	return nil
}

// signalKeys returns the sorted keys of a signal payload, or none when it is empty or unreadable.
func signalKeys(payload string) []string {
	var p map[string]string
	if payload == "" || json.Unmarshal([]byte(payload), &p) != nil {
		return nil
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
