package engine

import (
	"database/sql"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// WorkflowRepo defines the interface for workflow persistence, matching repository.WorkflowRepository.
type WorkflowRepo interface {
	GetChildrenByParentID(parentID int64, onlyActive bool) (*[]domain.Workflow, error)
	UpdateWorkflowStatus(id int64, status string) error
	UpdateWorkflowStartingTime(id int64) error
	UpdateState(id int64, state string) error
	SaveWorkflowVariables(id int64, vars string) error
	WakeParentWorkflow(parentID int64) error
	Save(wf *domain.Workflow) (int64, error)
	FindByID(id int64) (*domain.Workflow, error)
	UpdateNextActivationSpecific(id int64, next time.Time) error
	UpdateNextActivationOffset(id int64, offset string) error
	ClearExecutorId(id int64) error
	IncrementRetryCounterAndSetNextActivation(id int64, activation time.Time) error
	FindPendingWorkflows(size int, executorGroup string) (*[]domain.Workflow, error)
	ClaimPendingWorkflows(executorID int64, executorGroup string, types []string, priority int, limit int, beforeClaim func(ids []int64)) (*[]domain.Workflow, error)
	SaveSignal(s *domain.WorkflowSignal) (int64, error)
	PendingSignals(workflowID int64) ([]domain.WorkflowSignal, error)
	ConsumeSignals(workflowID int64, stateVars string, state string, ids []int64) error
	WakeIfSignalled(workflowID int64) error
	MarkWorkflowAsScheduledForExecution(id int64, executorId int64, modified time.Time) bool
	FindStuckWorkflows(minutesRepair string, executorGroup string, limit int) (*[]domain.Workflow, error)
	LockWorkflowByModified(id int64, modified time.Time) bool
	FindHeldByExecutor(executorID int64, cutoff time.Time, limit int) (*[]domain.Workflow, error)
	ReleaseHeldWorkflow(id int64, executorID int64, modified time.Time) bool
	SearchWorkflows(req models.SearchWorkflowRequest) (*[]domain.Workflow, error)
	GetTopExecuting(limit int) (*[]domain.Workflow, error)
	GetNextToExecute(limit int) (*[]domain.Workflow, error)
	GetWorkflowOverview() ([]repository.WorkflowOverviewRow, error)
	GetDefinitionStateOverview(workflowType string) ([]repository.DefinitionStateRow, error)
	FindByExternalId(id string) (*domain.Workflow, error)
	SaveWorkflowVariablesAndTouch(id int64, vars string) error
	FindExecutingByExecutors(executorIDs []int64, limit int) (*[]domain.Workflow, error)
	GetOverdueSummary(priority int) (count int, oldest sql.NullTime, err error)
}

// WorkflowActionRepo defines the interface for workflow action persistence.
type WorkflowActionRepo interface {
	Save(a *domain.WorkflowAction) (int64, error)
	FindAllByWorkflowID(workflowID int64) (*[]domain.WorkflowAction, error)
}

// ExecutorRepo defines the interface for executor persistence.
type ExecutorRepo interface {
	Save(e *domain.Executor) (int64, error)
	UpdateHeartbeat(id int64, ts time.Time, busyWorkers int, queueDepth int) error
	GetExecutorsActiveSince(since time.Time) ([]*domain.Executor, error)
	GetExecutorsByLastActive(limit int) ([]*domain.Executor, error)
}

// ExecutorStatsRepo defines the interface for per-executor stats persistence.
type ExecutorStatsRepo interface {
	Save(s *domain.ExecutorStat) error
	FindSince(executorIDs []int64, since time.Time) ([]domain.ExecutorStat, error)
	SumRunsByExecutor(executorIDs []int64) (map[int64]int64, error)
	DeleteOlderThan(cutoff time.Time) (int64, error)
}

// ArchiveRepo defines the interface for workflow archiving, matching repository.ArchiveRepository.
type ArchiveRepo interface {
	ArchiveBatch(executorGroup string, cutoff time.Time, batchSize int) (int, error)
	DeleteArchivedBatch(executorGroup string, cutoff time.Time, batchSize int) (int, error)
	TrimActions(executorGroup string, maxActions int, maxWorkflows int) (int64, error)
	FindArchivedByID(id int64) (*domain.Workflow, error)
	FindArchivedByExternalID(externalID string) (*domain.Workflow, error)
	FindArchivedActions(workflowID int64) (*[]domain.WorkflowAction, error)
	FindArchivedChildren(parentID int64) (*[]domain.Workflow, error)
	LowestLiveID(workflowType, externalID string) (int64, bool, error)
	ReleaseAtRestExternalID(workflowType, externalID string) (int64, error)
	Restore(id int64, username string) error
}

// DefinitionRepo defines the interface for workflow definition persistence.
type DefinitionRepo interface {
	FindAll() (*[]domain.WorkflowDefinition, error)
	FindByName(name string) (*domain.WorkflowDefinition, error)
	Save(def *domain.WorkflowDefinition) error
}

// UserRepo defines the interface for user persistence.
type UserRepo interface {
	FindBySessionID(sessionID string, now time.Time) (*domain.User, error)
	FindByApiKey(apiKey string) (*domain.User, error)
	FindAll() (*[]domain.User, error)
	Save(user *domain.User) (int64, error)
	FindById(id int64) (*domain.User, error)
	DeleteById(id int64) error
	FindByUsername(username string) (*domain.User, error)
	UpdateSession(userID int64, sessionID string, expiry time.Time) error
	ClearSessionBySessionID(sessionID string) error
	UpdateUser(id int64, username string, apiKey sql.NullString, enabled sql.NullBool, role string) error
	UpdatePassword(id int64, passwordHash string) error
	CountEnabledAdmins() (int, error)
}
