package controllers

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// handleSignalWorkflow sends a signal to a workflow (by id or external id): 202 with the signal id, 400 for
// a request without a name or with a state the workflow does not have, 404 for an unknown workflow and 409
// for one that has ended.
func (c *WorkflowsController) handleSignalWorkflow(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	var wf *domain.Workflow
	if id, err := strconv.ParseInt(idStr, 10, 64); err == nil {
		wf, _ = c.WorkflowRepo.FindByID(id)
	}
	if wf == nil {
		wf, _ = c.WorkflowRepo.FindByExternalId(idStr)
	}
	if wf == nil {
		http.Error(w, "workflow not found", http.StatusNotFound)
		return
	}
	var req models.SignalRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid JSON payload", http.StatusBadRequest)
		return
	}
	signalID, err := c.WorkflowManager.SendSignal(r.Context(), wf.ID, req)
	var invalid *engine.InvalidSignalError
	switch {
	case errors.As(err, &invalid):
		http.Error(w, invalid.Msg, http.StatusBadRequest)
		return
	case errors.Is(err, engine.ErrWorkflowNotFound):
		http.Error(w, "workflow not found", http.StatusNotFound)
		return
	case errors.Is(err, engine.ErrWorkflowEnded):
		http.Error(w, "workflow has ended ("+wf.Status+"); a signal would never be delivered", http.StatusConflict)
		return
	case err != nil:
		slog.Error("SendSignal failed", "error", err)
		http.Error(w, "failed to store signal", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(models.SignalResponse{SignalID: signalID})
}
