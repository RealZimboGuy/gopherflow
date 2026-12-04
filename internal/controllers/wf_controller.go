package controllers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"

	"log/slog"
	"net/http"
	"strconv"
	"time"
)

// WorkflowsController holds dependencies for workflow HTTP endpoints.
type WorkflowsController struct {
	AuthController
	WorkflowRepo       engine.WorkflowRepo
	WorkflowActionRepo engine.WorkflowActionRepo
	WorkflowManager    *engine.WorkflowManager
}

func NewWorkflowsController(workflowRepo engine.WorkflowRepo, workflowActionsRepo engine.WorkflowActionRepo, workflowManager *engine.WorkflowManager,
	userRepo engine.UserRepo) *WorkflowsController {
	return &WorkflowsController{WorkflowRepo: workflowRepo, WorkflowActionRepo: workflowActionsRepo, WorkflowManager: workflowManager, AuthController: AuthController{
		UserRepo: userRepo,
	}}
}

func (c *WorkflowsController) handleGetWorkflowById(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	idStr := r.PathValue("id")
	if idStr == "" {
		http.Error(w, "id is required", http.StatusBadRequest)
		return
	}

	id, err := strconv.Atoi(idStr)
	if err != nil {
		http.Error(w, "id is an integer", http.StatusBadRequest)
		return
	}

	id64 := int64(id)
	apiResult, err := c.WorkflowManager.GetWorkflow(id64)
	if errors.Is(err, engine.ErrWorkflowNotFound) {
		http.Error(w, "workflow not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("Failed to load workflow", "id", id64, "error", err)
		http.Error(w, "failed to load workflow", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(apiResult)

}

func (c *WorkflowsController) handleGetWorkflowByExternalId(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	externalId := r.PathValue("externalId")
	if externalId == "" {
		http.Error(w, "externalId is required", http.StatusBadRequest)
		return
	}

	apiResult, err := c.WorkflowManager.GetWorkflowByExternalID(externalId)
	if errors.Is(err, engine.ErrWorkflowNotFound) {
		http.Error(w, "workflow not found", http.StatusNotFound)
		return
	}
	if err != nil {
		slog.Error("Failed to load workflow", "externalId", externalId, "error", err)
		http.Error(w, "failed to load workflow", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(apiResult)
}

func (c *WorkflowsController) handleCreateWorkflow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var req models.CreateWorkflowRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}

	err := c.validateCreateWorkflow(r.Context(), req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	id, err := createWorkflow(r.Context(), c, req)

	if err != nil {
		slog.Error("Failed to save workflow", "error", err)
		http.Error(w, "failed to create workflow", http.StatusInternalServerError)
		return
	}

	c.WorkflowManager.Wakeup()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(models.CreateWorkflowResponse{ID: id})
}

// BuiltInCreateMessage is returned when someone tries to create an instance of a framework-owned workflow by hand.
// BuiltInCreateMessage is the 400 body for an attempt to create the built-in maintenance workflow.
const BuiltInCreateMessage = engine.BuiltInCreateMessage

// validateCreateWorkflow checks a create request against this node's registry; the error is a 400.
func (c *WorkflowsController) validateCreateWorkflow(ctx context.Context, req models.CreateWorkflowRequest) error {
	return c.WorkflowManager.ValidateCreate(req)
}

// validateCreateWorkflow checks the fields of a create request that need no registry.
func validateCreateWorkflow(ctx context.Context, req models.CreateWorkflowRequest) error {
	return engine.ValidateCreateRequest(req)
}

func createWorkflow(ctx context.Context, c *WorkflowsController, req models.CreateWorkflowRequest) (int64, error) {
	id, _, err := c.WorkflowManager.CreateWorkflow(ctx, req)
	return id, err
}

func (c *WorkflowsController) handleCreateAndWaitWorkflow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req models.CreateAndWaitRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	if err := c.validateCreateWorkflow(r.Context(), req.CreateWorkflowRequest); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id, err := createWorkflow(r.Context(), c, req.CreateWorkflowRequest)
	if err != nil {
		slog.Error("Failed to save workflow", "error", err)
		http.Error(w, "failed to create workflow", http.StatusInternalServerError)
		return
	}
	c.WorkflowManager.Wakeup()
	c.waitAndRespond(w, r, id, req.WaitForStates, req.WaitSeconds, req.CheckSeconds)
}

// waitAndRespond waits up to waitSeconds (at least 1) for the workflow to reach one of states, checking
// every checkSeconds (at least 1), and writes it, or 504 on timeout.
func (c *WorkflowsController) waitAndRespond(w http.ResponseWriter, r *http.Request, id int64, states []string, waitSeconds, checkSeconds int) {
	waitSeconds, checkSeconds = max(waitSeconds, 1), max(checkSeconds, 1)
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(waitSeconds)*time.Second)
	defer cancel()
	wf, err := c.WorkflowManager.WaitForState(ctx, id, states, time.Duration(checkSeconds)*time.Second)
	if err != nil {
		writeOpError(w, err, "load workflow")
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

func (c *WorkflowsController) handleSearchWorkflows(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req models.SearchWorkflowRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	resp, err := c.WorkflowManager.Search(req)
	if err != nil {
		writeOpError(w, err, "search workflows")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleRestoreWorkflow moves an archived workflow (and its actions and archived children) back to the live tables.
func (c *WorkflowsController) handleRestoreWorkflow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id is an integer", http.StatusBadRequest)
		return
	}
	wf, err := c.WorkflowManager.Restore(actorContext(r), id)
	if err != nil {
		writeOpError(w, err, "restore workflow")
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

// handleUpdateWorkflowState updates the workflow's state and optionally next activation, with optimistic lock semantics
func (c *WorkflowsController) handleUpdateWorkflowState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	wf, err := c.resolve(r)
	if err != nil {
		writeOpError(w, err, "load workflow")
		return
	}
	var req models.UpdateWorkflowStateRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	if _, err := c.WorkflowManager.ChangeState(actorContext(r), wf.ID, models.ChangeStateRequest{State: req.State, NextActivation: req.NextActivation}); err != nil {
		writeOpError(w, err, "update state")
		return
	}
	writeJSON(w, http.StatusOK, models.UpdateWorkflowStateResponse{OK: true})
}

// handleUpdateWorkflowState updates the workflow's state and optionally next activation, with optimistic lock semantics
func (c *WorkflowsController) handleUpdateWorkflowStateAndWait(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	wf, err := c.resolve(r)
	if err != nil {
		writeOpError(w, err, "load workflow")
		return
	}
	var req models.UpdateWorkflowStateAndWaitRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	change := models.ChangeStateRequest{
		State:          req.UpdateWorkflowStateRequest.State,
		NextActivation: req.UpdateWorkflowStateRequest.NextActivation,
		FromStates:     req.FromStates,
	}
	if req.UpdateStateVarRequest.Key != "" {
		change.StateVars = map[string]string{req.UpdateStateVarRequest.Key: req.UpdateStateVarRequest.Value}
	}
	if _, err := c.WorkflowManager.ChangeState(actorContext(r), wf.ID, change); err != nil {
		writeOpError(w, err, "update state")
		return
	}
	c.waitAndRespond(w, r, wf.ID, req.WaitForStates, req.WaitSeconds, req.CheckSeconds)
}

// handleUpdateStateVar upserts a single state var key/value; only modified date should change; action created.
func (c *WorkflowsController) handleUpdateStateVar(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	wf, err := c.resolve(r)
	if err != nil {
		writeOpError(w, err, "load workflow")
		return
	}
	var req models.UpdateStateVarRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	if err := c.WorkflowManager.SetStateVariables(actorContext(r), wf.ID, map[string]string{req.Key: req.Value}); err != nil {
		writeOpError(w, err, "update state var")
		return
	}
	writeJSON(w, http.StatusOK, models.UpdateStateVarResponse{OK: true})
}

// handleListWorkflowDefinitions returns a list of all workflow definitions
func (c *WorkflowsController) handleListWorkflowDefinitions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	defs, err := c.WorkflowManager.ListWorkflowDefinitions()
	if err != nil {
		slog.Error("Failed to list workflow definitions", "error", err)
		http.Error(w, "Failed to load definitions", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(defs)
}

// handleGetWorkflowDefinitionByName returns a specific workflow definition by name
func (c *WorkflowsController) handleGetWorkflowDefinitionByName(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	name := r.PathValue("name")
	if name == "" {
		http.Error(w, "name is required", http.StatusBadRequest)
		return
	}

	def, err := c.WorkflowManager.GetWorkflowDefinitionByName(name)
	if err != nil {
		slog.Error("Failed to get workflow definition", "name", name, "error", err)
		http.Error(w, "Definition not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(def)
}

// errWorkflowExecuting is returned for a manual change to a workflow a worker holds.
const errWorkflowExecuting = "workflow is executing, try again"

// requestUsername is the authenticated user of r, as set by the auth middleware for both console sessions and
// API keys, or "unknown" when the request carries none. It names who did something in a workflow's action log.
func requestUsername(r *http.Request) string {
	if u, ok := r.Context().Value(core.CtxKeyUsername).(string); ok && u != "" {
		return u
	}
	return "unknown"
}

// actorContext returns the request context with the username the action log should record: the signed-in
// user, or "unknown" as before when the request carries none.
func actorContext(r *http.Request) context.Context {
	return context.WithValue(r.Context(), core.CtxKeyUsername, requestUsername(r))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeOpError maps an error from an engine operation to the REST status code: 400 for a request that can
// never succeed, 404 not found, 409 running, busy or external id in use, 504 when a wait times out, 500
// otherwise (logged; what names the operation in the message).
func writeOpError(w http.ResponseWriter, err error, what string) {
	var invalid *engine.InvalidRequestError
	var inUse *repository.ExternalIDInUseError
	switch {
	case errors.As(err, &invalid):
		http.Error(w, invalid.Msg, http.StatusBadRequest)
	case errors.Is(err, engine.ErrWorkflowNotFound):
		http.Error(w, "workflow not found", http.StatusNotFound)
	case errors.Is(err, engine.ErrWorkflowRunning):
		http.Error(w, errWorkflowExecuting, http.StatusConflict)
	case errors.Is(err, engine.ErrWorkflowBusy), errors.As(err, &inUse):
		http.Error(w, err.Error(), http.StatusConflict)
	case errors.Is(err, context.DeadlineExceeded):
		http.Error(w, "timeout waiting for workflow result", http.StatusGatewayTimeout)
	default:
		slog.Error("Failed to "+what, "error", err)
		http.Error(w, "failed to "+what, http.StatusInternalServerError)
	}
}

// resolve finds the workflow named by the {id} path value, a numeric id or an external id.
func (c *WorkflowsController) resolve(r *http.Request) (*domain.Workflow, error) {
	ref := strings.TrimSpace(r.PathValue("id"))
	if ref == "" {
		return nil, &engine.InvalidRequestError{Msg: "id is required"}
	}
	return c.WorkflowManager.ResolveRef(ref)
}
