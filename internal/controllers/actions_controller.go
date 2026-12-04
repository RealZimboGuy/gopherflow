package controllers

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
)

type ActionsController struct {
	AuthController
	WorkflowRepo       engine.WorkflowRepo
	WorkflowActionRepo engine.WorkflowActionRepo
	// ArchiveRepo, when set, serves actions of workflows that are no longer live.
	ArchiveRepo engine.ArchiveRepo
}

func NewActionsController(workflowRepo engine.WorkflowRepo,
	workflowActionsRepo engine.WorkflowActionRepo, userRepo engine.UserRepo) *ActionsController {
	return &ActionsController{WorkflowRepo: workflowRepo,
		WorkflowActionRepo: workflowActionsRepo, AuthController: AuthController{
			UserRepo: userRepo,
		}}
}

func (c *ActionsController) handleGetActionsForWorkflow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr) // convert to int
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}

	results, err := engine.LoadActions(c.WorkflowRepo, c.WorkflowActionRepo, c.ArchiveRepo, int64(id))
	if err != nil {
		slog.Error("Failed to load actions", "id", id, "error", err)
		http.Error(w, "failed to load actions", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(results)
}
