package maintenance

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/RealZimboGuy/gopherflow/internal/repository"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// EnsureInstance inserts the maintenance instance for the executor group when
// GFLOW_MAINTENANCE_ENABLED is true and no live instance exists yet.
func EnsureInstance(workflows engine.WorkflowRepo, archive engine.ArchiveRepo, clock core.Clock, executorGroup string) error {
	if config.GetSystemSettingString(config.MAINTENANCE_ENABLED) != "true" {
		return nil
	}
	externalID := ExternalID(executorGroup)
	_, found, err := archive.LowestLiveID(WorkflowType, externalID)
	if err != nil {
		return fmt.Errorf("look up maintenance workflow: %w", err)
	}
	if found {
		return nil
	}
	vars, err := json.Marshal(DefaultStateVars())
	if err != nil {
		return err
	}
	now := clock.Now()
	_, err = workflows.Save(&domain.Workflow{
		Status:         "NEW",
		Created:        now,
		Modified:       now,
		NextActivation: sql.NullTime{Time: now, Valid: true},
		ExecutorGroup:  executorGroup,
		WorkflowType:   WorkflowType,
		ExternalID:     externalID,
		State:          StateInit,
		StateVars:      sql.NullString{String: string(vars), Valid: true},
	})
	if repository.IsDuplicateKey(err) {
		return nil // another node created it first
	}
	if err != nil {
		return fmt.Errorf("create maintenance workflow: %w", err)
	}
	return nil
}
