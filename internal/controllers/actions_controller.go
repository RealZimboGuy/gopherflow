package controllers

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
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

	results, err := c.WorkflowActionRepo.FindAllByWorkflowID(int64(id))
	if err != nil {
		slog.Error("Failed to search workflows", "error", err)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	// no live actions: the workflow may be in the archive
	if c.ArchiveRepo != nil && (results == nil || len(*results) == 0) {
		_, ferr := c.WorkflowRepo.FindByID(int64(id))
		if ferr != nil && !errors.Is(ferr, sql.ErrNoRows) {
			slog.Error("Failed to look up workflow", "id", id, "error", ferr)
			http.Error(w, "failed to load actions", http.StatusInternalServerError)
			return
		}
		if errors.Is(ferr, sql.ErrNoRows) {
			archived, aerr := c.ArchiveRepo.FindArchivedActions(int64(id))
			if aerr != nil {
				slog.Error("Failed to load archived actions", "id", id, "error", aerr)
				http.Error(w, "failed to load actions", http.StatusInternalServerError)
				return
			}
			if archived == nil {
				archived = &[]domain.WorkflowAction{}
			}
			results = archived
		}
	}
	if results != nil {

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(results)
		return
	}

}
