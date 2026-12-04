package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// GetWorkflow returns a workflow by id, from the live tables or, when it is not live, the archive.
// It returns ErrWorkflowNotFound when neither holds it.
func (wm *WorkflowManager) GetWorkflow(id int64) (*models.WorkflowApiResponse, error) {
	wf, err := wm.WorkflowRepo.FindByID(id)
	if errors.Is(err, sql.ErrNoRows) && wm.ArchiveRepo != nil {
		wf, err = wm.ArchiveRepo.FindArchivedByID(id)
	}
	return workflowResult(wf, err)
}

// GetWorkflowByExternalID returns the live workflow with this external id or, when there is none, the most
// recent archived one. It returns ErrWorkflowNotFound when neither holds it.
func (wm *WorkflowManager) GetWorkflowByExternalID(externalID string) (*models.WorkflowApiResponse, error) {
	wf, err := wm.WorkflowRepo.FindByExternalId(externalID)
	if errors.Is(err, sql.ErrNoRows) && wm.ArchiveRepo != nil {
		wf, err = wm.ArchiveRepo.FindArchivedByExternalID(externalID)
	}
	return workflowResult(wf, err)
}

// SendSignalByExternalID is SendSignal for the live workflow with this external id. An archived workflow has
// ended, so it is not found here.
func (wm *WorkflowManager) SendSignalByExternalID(ctx context.Context, externalID string, req models.SignalRequest) (int64, error) {
	wf, err := wm.WorkflowRepo.FindByExternalId(externalID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && wf == nil) {
		return 0, ErrWorkflowNotFound
	}
	if err != nil {
		return 0, err
	}
	return wm.SendSignal(ctx, wf.ID, req)
}

func workflowResult(wf *domain.Workflow, err error) (*models.WorkflowApiResponse, error) {
	if errors.Is(err, sql.ErrNoRows) || (err == nil && wf == nil) {
		return nil, ErrWorkflowNotFound
	}
	if err != nil {
		return nil, err
	}
	resp := WorkflowResponse(wf)
	return &resp, nil
}

// WorkflowResponse converts a stored workflow to the form the REST API and the Go API return: state
// variables as a map and null times as zero values.
func WorkflowResponse(wf *domain.Workflow) models.WorkflowApiResponse {
	stateVars := make(map[string]string)
	if wf.StateVars.Valid && len(wf.StateVars.String) > 0 {
		if err := json.Unmarshal([]byte(wf.StateVars.String), &stateVars); err != nil {
			slog.Warn("Failed to parse state vars", "id", wf.ID, "error", err)
		}
	}
	resp := models.WorkflowApiResponse{
		ID:             wf.ID,
		Status:         wf.Status,
		ExecutionCount: wf.ExecutionCount,
		RetryCount:     wf.RetryCount,
		Created:        wf.Created,
		Modified:       wf.Modified,
		NextActivation: wf.NextActivation.Time,
		Started:        wf.Started.Time,
		ExecutorID:     wf.ExecutorID.String,
		ExecutorGroup:  wf.ExecutorGroup,
		Priority:       models.PriorityName(wf.Priority),
		WorkflowType:   wf.WorkflowType,
		ExternalID:     wf.ExternalID,
		BusinessKey:    wf.BusinessKey,
		State:          wf.State,
		StateVars:      stateVars,
	}
	if wf.Archived.Valid {
		resp.Archived = true
		at := wf.Archived.Time
		resp.ArchivedAt = &at
	}
	return resp
}
