package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// The operations in this file are the single implementation behind both the REST API and the Go API
// (gopherflow.App). The REST handlers only decode the request and map these errors to status codes.

// ErrWorkflowRunning is returned when a change needs the workflow at rest but it is SCHEDULED or EXECUTING.
var ErrWorkflowRunning = errors.New("workflow is executing; retry when it is not running")

// ErrWorkflowBusy is returned when the workflow changed between being read and being locked for a change.
var ErrWorkflowBusy = errors.New("unable to acquire lock; workflow busy")

// InvalidRequestError is a request that can never succeed as sent: a missing field, an unknown state, a
// from-state that does not match. The REST API answers it with 400.
type InvalidRequestError struct{ Msg string }

func (e *InvalidRequestError) Error() string { return e.Msg }

func invalidRequest(format string, args ...any) error {
	return &InvalidRequestError{Msg: fmt.Sprintf(format, args...)}
}

// actor is the name recorded in the action log for a change: the username in ctx, or "system".
func actor(ctx context.Context) string {
	if u, ok := ctx.Value(core.CtxKeyUsername).(string); ok && u != "" {
		return u
	}
	return "system"
}

// ResolveRef finds a live workflow by numeric id or, failing that, by external id, as the REST paths allow.
func (wm *WorkflowManager) ResolveRef(ref string) (*domain.Workflow, error) {
	if id, err := strconv.ParseInt(ref, 10, 64); err == nil {
		if wf, err := wm.WorkflowRepo.FindByID(id); err == nil && wf != nil {
			return wf, nil
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	return wm.FindLiveByExternalID(ref)
}

// FindLiveByExternalID finds a live (not archived) workflow by external id, or ErrWorkflowNotFound.
func (wm *WorkflowManager) FindLiveByExternalID(externalID string) (*domain.Workflow, error) {
	return wm.findLive(func() (*domain.Workflow, error) { return wm.WorkflowRepo.FindByExternalId(externalID) })
}

func (wm *WorkflowManager) findLive(find func() (*domain.Workflow, error)) (*domain.Workflow, error) {
	wf, err := find()
	if errors.Is(err, sql.ErrNoRows) || (err == nil && wf == nil) {
		return nil, ErrWorkflowNotFound
	}
	return wf, err
}

// stateCheck reports whether state is a state of workflowType. known is false when this node does not have
// the type registered (it may run elsewhere); then the state cannot be checked here.
func (wm *WorkflowManager) stateCheck(workflowType, state string) (ok, known bool) {
	if wm.WorkflowRegistry == nil {
		return false, false
	}
	factory, found := (*wm.WorkflowRegistry)[workflowType]
	if !found {
		return false, false
	}
	return definitionHasState(factory(), state), true
}

// ChangeState moves a live workflow to req.State, merges req.StateVars and makes it due at req.NextActivation
// (now when nil). It works on a workflow in any status except running (SCHEDULED, EXECUTING): a FINISHED,
// FAILED or ERROR workflow is reopened. Each change is written to the action log under the user in ctx.
func (wm *WorkflowManager) ChangeState(ctx context.Context, id int64, req models.ChangeStateRequest) (*models.WorkflowApiResponse, error) {
	state := strings.TrimSpace(req.State)
	if state == "" {
		return nil, invalidRequest("state is required")
	}
	wf, err := wm.findLive(func() (*domain.Workflow, error) { return wm.WorkflowRepo.FindByID(id) })
	if err != nil {
		return nil, err
	}
	if ok, known := wm.stateCheck(wf.WorkflowType, state); known && !ok {
		return nil, invalidRequest("state %q is not a state of workflow type %s", state, wf.WorkflowType)
	}
	if len(req.FromStates) > 0 && !slices.Contains(req.FromStates, wf.State) {
		return nil, invalidRequest("current state %s is not in the expected from states %v", wf.State, req.FromStates)
	}
	if wf.Status == "SCHEDULED" || wf.Status == "EXECUTING" {
		return nil, ErrWorkflowRunning
	}
	if !wm.WorkflowRepo.LockWorkflowByModified(wf.ID, wf.Modified) {
		return nil, ErrWorkflowBusy
	}
	if err := wm.WorkflowRepo.UpdateState(wf.ID, state); err != nil {
		return nil, err
	}
	wm.logChange(wf, fmt.Sprintf("User %s manually changed state to %s", actor(ctx), state))
	if len(req.StateVars) > 0 {
		if err := wm.mergeStateVars(ctx, wf, req.StateVars); err != nil {
			return nil, err
		}
	}
	next := time.Now()
	if req.NextActivation != nil {
		next = *req.NextActivation
	}
	if err := wm.WorkflowRepo.UpdateNextActivationSpecific(wf.ID, next); err != nil {
		return nil, err
	}
	wm.Wakeup()
	return wm.GetWorkflow(wf.ID)
}

// SetStateVariables merges vars into a live workflow's state variables and logs each key changed. A run in
// progress still writes its own copy back when it ends.
func (wm *WorkflowManager) SetStateVariables(ctx context.Context, id int64, vars map[string]string) error {
	if len(vars) == 0 {
		return invalidRequest("at least one state variable is required")
	}
	for k := range vars {
		if strings.TrimSpace(k) == "" {
			return invalidRequest("key is required")
		}
	}
	wf, err := wm.findLive(func() (*domain.Workflow, error) { return wm.WorkflowRepo.FindByID(id) })
	if err != nil {
		return err
	}
	return wm.mergeStateVars(ctx, wf, vars)
}

func (wm *WorkflowManager) mergeStateVars(ctx context.Context, wf *domain.Workflow, set map[string]string) error {
	vars := map[string]string{}
	if wf.StateVars.Valid && wf.StateVars.String != "" {
		_ = json.Unmarshal([]byte(wf.StateVars.String), &vars)
	}
	keys := make([]string, 0, len(set))
	for k, v := range set {
		k = strings.TrimSpace(k)
		vars[k] = v
		keys = append(keys, k)
	}
	b, err := json.Marshal(vars)
	if err != nil {
		return err
	}
	if err := wm.WorkflowRepo.SaveWorkflowVariablesAndTouch(wf.ID, string(b)); err != nil {
		return err
	}
	wf.StateVars = sql.NullString{String: string(b), Valid: true}
	sort.Strings(keys)
	for _, k := range keys {
		wm.logChange(wf, fmt.Sprintf("User %s updated state var: %s", actor(ctx), k))
	}
	return nil
}

func (wm *WorkflowManager) logChange(wf *domain.Workflow, text string) {
	_, _ = wm.WorkflowActionRepo.Save(&domain.WorkflowAction{WorkflowID: wf.ID, ExecutionCount: wf.RetryCount,
		Type: "LOG", Name: wf.State, Text: text, DateTime: time.Now()})
}

// WaitForState polls a workflow every poll (1s when 0) until its state is one of states (any state when
// states is empty) and returns it. It returns ctx's error when ctx ends first.
func (wm *WorkflowManager) WaitForState(ctx context.Context, id int64, states []string, poll time.Duration) (*models.WorkflowApiResponse, error) {
	if poll <= 0 {
		poll = time.Second
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		wf, err := wm.GetWorkflow(id)
		if err != nil && !errors.Is(err, ErrWorkflowNotFound) {
			return nil, err
		}
		if err == nil && (len(states) == 0 || slices.Contains(states, wf.State)) {
			return wf, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// Restore moves an archived workflow (and any archived parent) back to the live tables and wakes the
// engine. It returns ErrWorkflowNotFound when the workflow is not archived, and a
// *repository.ExternalIDInUseError when a live workflow already has its external id.
func (wm *WorkflowManager) Restore(ctx context.Context, id int64) (*models.WorkflowApiResponse, error) {
	if wm.ArchiveRepo == nil {
		return nil, ErrWorkflowNotFound
	}
	if err := wm.ArchiveRepo.Restore(id, actor(ctx)); err != nil {
		if errors.Is(err, repository.ErrNotArchived) {
			return nil, ErrWorkflowNotFound
		}
		return nil, err
	}
	wm.Wakeup()
	wf, err := wm.GetWorkflow(id)
	if err != nil {
		// the restore is committed; do not misreport it as a failure
		slog.Error("Failed to load restored workflow", "id", id, "error", err)
		return &models.WorkflowApiResponse{ID: id}, nil
	}
	return wf, nil
}

// Search searches live workflows, or archived ones when req.Archived is set. Limit is at most 1000.
func (wm *WorkflowManager) Search(req models.SearchWorkflowRequest) (*models.SearchWorkflowResponse, error) {
	if req.Limit > 1000 {
		return nil, invalidRequest("limit cannot be greater than 1000")
	}
	if _, err := models.ParsePriority(req.Priority); err != nil {
		return nil, invalidRequest("%v", err)
	}
	results, err := wm.WorkflowRepo.SearchWorkflows(req)
	if err != nil {
		return nil, err
	}
	resp := &models.SearchWorkflowResponse{Offset: req.Offset, Workflows: []domain.Workflow{}}
	if results != nil {
		resp.Workflows = *results
	}
	resp.Results = len(resp.Workflows)
	return resp, nil
}

// GetActions returns a workflow's action history, from the archive when the workflow is no longer live.
func (wm *WorkflowManager) GetActions(id int64) ([]domain.WorkflowAction, error) {
	return LoadActions(wm.WorkflowRepo, wm.WorkflowActionRepo, wm.ArchiveRepo, id)
}

// LoadActions is GetActions for callers that hold the repositories rather than a manager. archive may be nil.
func LoadActions(workflows WorkflowRepo, actions WorkflowActionRepo, archive ArchiveRepo, id int64) ([]domain.WorkflowAction, error) {
	results, err := actions.FindAllByWorkflowID(id)
	if err != nil {
		return nil, err
	}
	if results != nil && len(*results) > 0 {
		return *results, nil
	}
	if archive != nil {
		_, ferr := workflows.FindByID(id)
		if ferr != nil && !errors.Is(ferr, sql.ErrNoRows) {
			return nil, ferr
		}
		if errors.Is(ferr, sql.ErrNoRows) {
			archived, aerr := archive.FindArchivedActions(id)
			if aerr != nil {
				return nil, aerr
			}
			if archived != nil {
				return *archived, nil
			}
		}
	}
	return []domain.WorkflowAction{}, nil
}
