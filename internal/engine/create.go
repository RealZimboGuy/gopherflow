package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// BuiltInCreateMessage is the error for an attempt to create the framework's own maintenance workflow.
const BuiltInCreateMessage = "gopherflowMaintenance is managed by GopherFlow and cannot be created manually"

// InvalidCreateError is a create request that can never succeed as sent: a missing field, an unknown or
// built-in workflow type, or an offset that cannot be read. The REST API answers it with 400.
type InvalidCreateError struct{ Msg string }

func (e *InvalidCreateError) Error() string { return e.Msg }

func invalidCreate(format string, args ...any) error {
	return &InvalidCreateError{Msg: fmt.Sprintf(format, args...)}
}

// ValidateCreateRequest checks the fields of a create request that need no registry: the required fields and
// the scheduling offset.
func ValidateCreateRequest(req models.CreateWorkflowRequest) error {
	if req.ExternalID == "" || req.ExecutorGroup == "" || req.WorkflowType == "" || req.BusinessKey == "" {
		return invalidCreate("externalId, executorGroup, workflowType and businessKey are required")
	}
	if req.NextActivationOffset != "" {
		if _, err := repository.ParsePostgresInterval(req.NextActivationOffset); err != nil {
			return invalidCreate("nextActivationOffset: %v", err)
		}
	}
	if _, err := models.ParsePriority(req.Priority); err != nil {
		return invalidCreate("%v", err)
	}
	return nil
}

// ValidateCreate is ValidateCreateRequest plus the checks that need this manager: the type must be
// registered here and must not be the built-in maintenance workflow.
func (wm *WorkflowManager) ValidateCreate(req models.CreateWorkflowRequest) error {
	if err := ValidateCreateRequest(req); err != nil {
		return err
	}
	if wm.IsBuiltInWorkflow(req.WorkflowType) {
		return invalidCreate(BuiltInCreateMessage)
	}
	if _, ok := (*wm.WorkflowRegistry)[req.WorkflowType]; !ok {
		return invalidCreate("unknown workflow type %q", req.WorkflowType)
	}
	return nil
}

// CreateWorkflow validates req and stores a new workflow. It is idempotent on the external id: when a
// workflow with that id already exists, its id is returned with created=false and nothing is written. The
// username in ctx, if any, is recorded in the state variable createdBy. It does not wake the engine.
func (wm *WorkflowManager) CreateWorkflow(ctx context.Context, req models.CreateWorkflowRequest) (id int64, created bool, err error) {
	if err := wm.ValidateCreate(req); err != nil {
		return 0, false, err
	}
	slog.InfoContext(ctx, "Creating workflow", "externalId", req.ExternalID, "businessKey", req.BusinessKey, "workflowType", req.WorkflowType)

	stateVars := make(map[string]string, len(req.StateVars)+1)
	for k, v := range req.StateVars {
		stateVars[k] = v
	}
	if s, ok := ctx.Value(core.CtxKeyUsername).(string); ok && s != "" {
		stateVars["createdBy"] = s
	}

	instance, err := CreateWorkflowInstance(wm, req.WorkflowType)
	if err != nil {
		return 0, false, err
	}

	if existing, _ := wm.WorkflowRepo.FindByExternalId(req.ExternalID); existing != nil {
		slog.WarnContext(ctx, "Workflow already exists", "externalId", req.ExternalID)
		return existing.ID, false, nil
	}

	now := time.Now().UTC()
	nextActivation := now
	if req.NextActivation != nil {
		nextActivation = *req.NextActivation
	} else if req.NextActivationOffset != "" {
		dur, _ := repository.ParsePostgresInterval(req.NextActivationOffset) // validated above
		nextActivation = now.Add(dur)
	}

	wf := &domain.Workflow{
		Status:         "NEW",
		Created:        now,
		Modified:       now,
		NextActivation: sql.NullTime{Time: nextActivation, Valid: true},
		ExecutorGroup:  req.ExecutorGroup,
		WorkflowType:   req.WorkflowType,
		ExternalID:     req.ExternalID,
		BusinessKey:    req.BusinessKey,
		State:          instance.InitialState(),
	}
	wf.Priority, _ = models.ParsePriority(req.Priority) // validated above
	if len(stateVars) > 0 {
		b, err := json.Marshal(stateVars)
		if err != nil {
			return 0, false, err
		}
		wf.StateVars = sql.NullString{String: string(b), Valid: true}
	}

	id, err = wm.WorkflowRepo.Save(wf)
	if repository.IsDuplicateKey(err) {
		// Another create with the same external id got in first: return that workflow.
		if existing, findErr := wm.WorkflowRepo.FindByExternalId(req.ExternalID); findErr == nil && existing != nil {
			slog.WarnContext(ctx, "Workflow already exists", "externalId", req.ExternalID)
			return existing.ID, false, nil
		}
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}
