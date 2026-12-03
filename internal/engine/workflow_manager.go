package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

type WorkflowManager struct {
	WorkflowRegistry   *map[string]func() core.Workflow
	WorkflowRepo       WorkflowRepo
	WorkflowActionRepo WorkflowActionRepo
	executorRepo       ExecutorRepo
	statsRepo          ExecutorStatsRepo
	DefinitionRepo     DefinitionRepo
	ArchiveRepo        ArchiveRepo
	stats              *StatsCollector
	executorID         int64
	wakeup             chan struct{}
	clock              core.Clock
	builtIn            map[string]bool
	unknownTypes       map[string]bool // type names already warned about; used by the poll loop only

	inFlightMu sync.Mutex
	inFlight   map[int64]struct{} // workflows this node has claimed and not yet finished running

	queue chan core.Workflow // claimed workflows waiting for a worker; made in StartEngine from ENGINE_BATCH_SIZE

	workers   sync.WaitGroup     // running worker goroutines
	runningMu sync.Mutex         // guards running
	running   map[int64]struct{} // workflows a worker is running right now
	bgDone    <-chan struct{}    // closed when the heartbeat and stats loops have stopped
	done      chan struct{}      // closed when the engine has stopped; see Done
}

// MarkBuiltIn records that the framework itself registered the workflow type name, so operators
// cannot create instances of it by hand.
func (wm *WorkflowManager) MarkBuiltIn(name string) {
	if wm.builtIn == nil {
		wm.builtIn = map[string]bool{}
	}
	wm.builtIn[name] = true
}

// IsBuiltInWorkflow reports whether name is a framework-owned workflow type (not one the application registered).
func (wm *WorkflowManager) IsBuiltInWorkflow(name string) bool {
	return wm.builtIn[name]
}

// ListWorkflowDefinitions exposes repository list for web/API layers.
func (wm *WorkflowManager) ListWorkflowDefinitions() (*[]domain.WorkflowDefinition, error) {
	return wm.DefinitionRepo.FindAll()
}

// GetWorkflowDefinitionByName exposes repository get by name for web/API layers.
func (wm *WorkflowManager) GetWorkflowDefinitionByName(name string) (*domain.WorkflowDefinition, error) {
	return wm.DefinitionRepo.FindByName(name)
}

// ListExecutors returns recent executors ordered by last_active desc.
func (wm *WorkflowManager) ListExecutors(limit int) ([]*domain.Executor, error) {
	return wm.executorRepo.GetExecutorsByLastActive(limit)
}

// ListExecutorsActiveSince returns executors whose last heartbeat is at or after since.
func (wm *WorkflowManager) ListExecutorsActiveSince(since time.Time) ([]*domain.Executor, error) {
	return wm.executorRepo.GetExecutorsActiveSince(since)
}

// ExecutorStatsSince returns the stats rows of the given executors from since onwards.
func (wm *WorkflowManager) ExecutorStatsSince(executorIDs []int64, since time.Time) ([]domain.ExecutorStat, error) {
	return wm.statsRepo.FindSince(executorIDs, since)
}

// ExecutorRunTotals returns the retained finished-run count per executor.
func (wm *WorkflowManager) ExecutorRunTotals(executorIDs []int64) (map[int64]int64, error) {
	return wm.statsRepo.SumRunsByExecutor(executorIDs)
}

// ExecutingByExecutors returns workflows currently executing on the given executors.
func (wm *WorkflowManager) ExecutingByExecutors(executorIDs []int64, limit int) (*[]domain.Workflow, error) {
	return wm.WorkflowRepo.FindExecutingByExecutors(executorIDs, limit)
}

// OverdueSummary returns how many workflows are past their activation time and the oldest such time.
func (wm *WorkflowManager) OverdueSummary() (int, sql.NullTime, error) {
	return wm.WorkflowRepo.GetOverdueSummary()
}

// SearchWorkflows delegates to the repository to search based on request filters.
func (wm *WorkflowManager) SearchWorkflows(req models.SearchWorkflowRequest) (*[]domain.Workflow, error) {
	return wm.WorkflowRepo.SearchWorkflows(req)
}

// TopExecuting exposes repository method for dashboard
func (wm *WorkflowManager) TopExecuting(limit int) (*[]domain.Workflow, error) {
	return wm.WorkflowRepo.GetTopExecuting(limit)
}

// NextToExecute exposes repository method for dashboard
func (wm *WorkflowManager) NextToExecute(limit int) (*[]domain.Workflow, error) {
	return wm.WorkflowRepo.GetNextToExecute(limit)
}

// Overview exposes grouped counts for home dashboard
func (wm *WorkflowManager) Overview() ([]repository.WorkflowOverviewRow, error) {
	return wm.WorkflowRepo.GetWorkflowOverview()
}

// DefinitionOverview exposes counts by state for a workflow type
func (wm *WorkflowManager) DefinitionOverview(workflowType string) ([]repository.DefinitionStateRow, error) {
	return wm.WorkflowRepo.GetDefinitionStateOverview(workflowType)
}

func NewWorkflowManager(workflowRepo WorkflowRepo, workflowActionRepo WorkflowActionRepo, executorRepo ExecutorRepo,
	statsRepo ExecutorStatsRepo, definitionRepo DefinitionRepo, WorkflowRegistry *map[string]func() core.Workflow, clock core.Clock) *WorkflowManager {
	return &WorkflowManager{
		WorkflowRegistry:   WorkflowRegistry,
		WorkflowRepo:       workflowRepo,
		WorkflowActionRepo: workflowActionRepo,
		executorRepo:       executorRepo,
		statsRepo:          statsRepo,
		DefinitionRepo:     definitionRepo,
		stats:              NewStatsCollector(),
		wakeup:             make(chan struct{}, 1),
		clock:              clock,
		done:               make(chan struct{}),
	}
}

// StartEngine starts polling for new workflows at the given interval
func (wm *WorkflowManager) StartEngine(ctx context.Context, pollInterval time.Duration) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	// Initialize workflow queue size from system setting ENGINE_BATCH_SIZE.
	// This happens before registration so the queue capacity can be recorded.
	queueSize := config.GetSystemSettingInteger(config.ENGINE_BATCH_SIZE)
	if queueSize <= 0 {
		queueSize = 10 // fallback default
	}
	wm.queue = make(chan core.Workflow, queueSize)

	// Register this executor instance, then report its load and stats until ctx is cancelled
	if registerExecutorInstance(ctx, wm) {
		wm.bgDone = wm.startBackgroundLoops(ctx, heartbeatInterval, statsFlushInterval(), statsCleanupInterval)
	}

	registerWorkflowDefinitions(ctx, wm)

	go startWorkflowRepairService(ctx, wm)
	go wm.orphanLoop(ctx)

	// log starting and number of workers
	slog.Info("Starting workflow engine", "workers", config.GetSystemSettingInteger(config.ENGINE_EXECUTOR_SIZE), "queue_size", queueSize)
	wm.startWorkers(ctx, config.GetSystemSettingInteger(config.ENGINE_EXECUTOR_SIZE))

	slog.Info("Workflow engine started", "poll_interval", pollInterval.String())

	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "Workflow engine stopping due to context cancel")
			wm.drain()
			return
		case <-ticker.C:
			wm.pollAndRunWorkflows(ctx)
		case <-wm.wakeup:
			wm.pollAndRunWorkflows(ctx)
		}

	}
}

// responsible for finding workflows that might have crashed half way and waking them up again
// these workflows will be in a state of SCHEDULED or EXECUTING and the executor will be last active more than 5 minutes ago
func startWorkflowRepairService(ctx context.Context, wm *WorkflowManager) {
	dur, _ := time.ParseDuration(config.GetSystemSettingString(config.ENGINE_STUCK_WORKFLOWS_INTERVAL))
	ticker := time.NewTicker(dur)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "Workflow repair service stopping due to context cancel")
			return
		case <-ticker.C:
			// Find stuck workflows and attempt to wake them up
			stuckWorkflows, err := wm.WorkflowRepo.FindStuckWorkflows(
				config.GetSystemSettingString(config.ENGINE_STUCK_WORKFLOWS_REPAIR_AFTER_MINUTES), config.GetSystemSettingString(config.ENGINE_EXECUTOR_GROUP),
				100)
			if err != nil {
				slog.Error("Error finding stuck workflows", "error", err)
				continue
			}
			for _, wf := range *stuckWorkflows {
				slog.Warn("Repairing stuck workflow", "workflow_id", wf.ID, "business_key", wf.BusinessKey, "Current State", wf.State, "Status", wf.Status)
				// Mark as scheduled and add to queue
				previousExecutorId := wf.ExecutorID
				exclusiveLock := wm.WorkflowRepo.LockWorkflowByModified(wf.ID, wf.Modified)
				if exclusiveLock {
					wm.stats.Repair()
					_, _ = wm.WorkflowActionRepo.Save(&domain.WorkflowAction{
						WorkflowID:     wf.ID,
						ExecutorID:     wm.executorID,
						ExecutionCount: 1,
						Type:           "REPAIRED",
						Name:           "REPAIRED",
						Text:           "Repaired and scheduled, previous executor was: " + fmt.Sprint(previousExecutorId.String),
						DateTime:       time.Now(),
					})
					//set the workflow to next execute now
					err := wm.WorkflowRepo.UpdateNextActivationSpecific(wf.ID, time.Now())
					if err != nil {
						slog.ErrorContext(ctx, "Failed to repair update workflow next activation", "workflow_id", wf.ID, "error", err)
					}
					err = wm.WorkflowRepo.ClearExecutorId(wf.ID)
					if err != nil {
						slog.ErrorContext(ctx, "Failed to repair clear executor id", "workflow_id", wf.ID, "error", err)
					}

				}
			}
		}
	}

}

func registerWorkflowDefinitions(ctx context.Context, wm *WorkflowManager) {

	for name := range *wm.WorkflowRegistry {
		def, err := wm.DefinitionRepo.FindByName(name)
		if err != nil {
			// Not found is the normal first-start path: the definition is
			// created below. Only a genuine lookup failure is worth a warning.
			if !errors.Is(err, sql.ErrNoRows) {
				slog.WarnContext(ctx, "Workflow definition lookup failed, will attempt create", "name", name, "error", err)
			}
			def = nil
		}

		flow := buildFlowChart(wm, name)
		instance, _ := CreateWorkflowInstance(wm, name)
		desc := instance.Description()

		for _, state := range instance.GetAllStates() {
			if state.StateType == models.StateNormal ||
				state.StateType == models.StateStart {
				//need to ensure that this function on the workflow correctly only has the ctx as a parameter
				typ := reflect.TypeOf(instance)
				m, ok := typ.MethodByName(state.Name)
				if !ok {
					panic(fmt.Sprintf("method %s not found in workflow definition %s", state.Name, name))
				}

				// Method signatures in Go always include the receiver as the first param.
				// So to enforce: func (w *Workflow) Foo(ctx context.Context)
				// method.Type.NumIn() must be 2 (receiver + ctx)
				if m.Type.NumIn() != 2 {
					panic(fmt.Sprintf(
						"Workflow:%s method:%s must have exactly one parameter: context.Context (found %d parameters)",
						name, state.Name, m.Type.NumIn()-1,
					))
				}

				ctxType := reflect.TypeOf((*context.Context)(nil)).Elem()
				if m.Type.In(1) != ctxType {
					panic(fmt.Sprintf(
						"method %s must take context.Context as its only parameter",
						state.Name,
					))
				}
			}

		}

		if def == nil {
			// Create new definition
			def = &domain.WorkflowDefinition{
				Name:        name,
				Description: desc,
				Created:     time.Now(),
				Updated:     time.Now(),
				FlowChart:   flow,
			}
			slog.InfoContext(ctx, "Saving workflow definition", "name", name)
			if err := wm.DefinitionRepo.Save(def); err != nil {
				slog.Error("Failed to save workflow definition", "name", name, "error", err)
			}
			continue
		}

		// Update existing definition
		slog.InfoContext(ctx, "Updating workflow definition", "name", name)
		def.Description = desc
		def.Updated = time.Now()
		def.FlowChart = flow
		if err := wm.DefinitionRepo.Save(def); err != nil {
			slog.Error("Failed to update workflow definition", "name", name, "error", err)
		}
	}

}
func buildFlowChart(wm *WorkflowManager, name string) string {
	var sb strings.Builder

	// Modern class styles
	errorClass := "fill:#FF6B6B,stroke:#C53030,stroke-width:2px,color:#fff,stroke-dasharray: 4 2,rx:10,ry:10;"
	doneClass := "fill:#4ECDC4,stroke:#1F9C8C,stroke-width:2px,color:#fff,stroke-dasharray: 4 2,rx:10,ry:10;"
	startClass := "fill:#5568FE,stroke:#3346FF,stroke-width:2px,color:#fff,stroke-dasharray: 4 2,rx:10,ry:10;"
	manualClass := "fill:#FFD93D,stroke:#E6C200,stroke-width:2px,color:#333,stroke-dasharray: 4 2,rx:10,ry:10;"
	normalClass := "fill:#F0F4F8,stroke:#B0C4DE,stroke-width:1px,color:#333,rx:10,ry:10;"

	inst, err := createWorkflow(wm, name)
	if err != nil {
		return fmt.Sprintf("flowchart TD\n    %s[Uninitialized]\n", name)
	}
	wf := inst

	states := wf.GetAllStates()
	transitions := wf.StateTransitions()
	//start := wf.InitialState()

	sb.WriteString("flowchart TD\n")

	// Build edges based on transitions (one-to-many)
	for from, tos := range transitions {
		for _, to := range tos {
			fmt.Fprintf(&sb, "    %s --> %s\n", from, to)
		}
	}

	// classDefs
	fmt.Fprintf(&sb, "    classDef errorClass %s\n", errorClass)
	fmt.Fprintf(&sb, "    classDef doneClass %s\n", doneClass)
	fmt.Fprintf(&sb, "    classDef startClass %s\n", startClass)
	fmt.Fprintf(&sb, "    classDef manualClass %s\n", manualClass)
	fmt.Fprintf(&sb, "    classDef normalClass %s\n", normalClass)

	// Assign classes based on state types
	for _, st := range states {
		switch st.StateType {
		case models.StateStart:
			fmt.Fprintf(&sb, "    class %s startClass;\n", st.Name)
		case models.StateEnd:
			fmt.Fprintf(&sb, "    class %s doneClass;\n", st.Name)
		case models.StateManual:
			fmt.Fprintf(&sb, "    class %s manualClass;\n", st.Name)
		case models.StateError:
			fmt.Fprintf(&sb, "    class %s errorClass;\n", st.Name)
		default:
			fmt.Fprintf(&sb, "    class %s normalClass;\n", st.Name)
		}
	}

	return sb.String()
}

// registerExecutorInstance saves this node as an executor, recording its
// capacity, and reports whether registration succeeded.
func registerExecutorInstance(ctx context.Context, wm *WorkflowManager) bool {
	hostname, err := os.Hostname()
	if err != nil {
		hostname = ""
	}
	name := resolveExecutorName(config.GetSystemSettingString("EXECUTOR_NAME"), hostname, os.Getenv("K_REVISION"), randomSuffix)
	now := time.Now()
	exec := &domain.Executor{
		Name:          name,
		Started:       now,
		LastActive:    now,
		Group:         config.GetSystemSettingString(config.ENGINE_EXECUTOR_GROUP),
		WorkerCount:   config.GetSystemSettingInteger(config.ENGINE_EXECUTOR_SIZE),
		QueueCapacity: cap(wm.queue),
		Version:       engineVersion(),
	}
	id, err := wm.executorRepo.Save(exec)
	if err != nil {
		slog.ErrorContext(ctx, "Failed to register executor", "error", err)
		return false
	}
	wm.executorID = id
	slog.InfoContext(ctx, "Registered executor", "executor_id", id, "name", name, "group", exec.Group,
		"workers", exec.WorkerCount, "queue_capacity", exec.QueueCapacity, "version", exec.Version)
	return true
}

// pollAndRunWorkflows queries the repository for new workflows and runs them
func (wm *WorkflowManager) pollAndRunWorkflows(ctx context.Context) {

	slog.Debug("Polling for new workflows")

	if len(wm.queue) >= config.GetSystemSettingInteger(config.ENGINE_BATCH_SIZE) {
		slog.Warn("workflow queue full, skipping pollAndRunWorkflows, possibly stuck workflows or long running workflows")
		return
	}

	workflows, err := wm.WorkflowRepo.FindPendingWorkflows(
		config.GetSystemSettingInteger(config.ENGINE_BATCH_SIZE),
		config.GetSystemSettingString(config.ENGINE_EXECUTOR_GROUP),
	)
	if err != nil {
		slog.Error("Error fetching workflows", "error", err)
		return
	}

	for _, wf := range *workflows {

		// A type this node has no code for is left unclaimed, so a node that does have it can run it.
		if _, known := (*wm.WorkflowRegistry)[wf.WorkflowType]; !known {
			wm.warnUnknownType(ctx, wf.WorkflowType)
			continue
		}

		// first we mark the workflow as running
		slog.InfoContext(ctx, "Marking workflow as scheduled for execution", "business_key", wf.BusinessKey, "externalId", wf.ExternalID)
		// Recorded before the claim, so the orphan check never sees a claimed row it does not know about.
		wm.hold(wf.ID)
		exclusiveLock := wm.WorkflowRepo.MarkWorkflowAsScheduledForExecution(wf.ID, wm.executorID, wf.Modified)

		if !exclusiveLock {
			wm.unhold(wf.ID)
			// Normal with several nodes: another one claimed it first. Nothing is written to the
			// workflow's history, which would cost an insert per lost claim.
			slog.DebugContext(ctx, "Did not get the claim on workflow, another executor has it", "workflow_id", wf.ID, "business_key", wf.BusinessKey, "externalId", wf.ExternalID)
			continue
		}
		_, _ = wm.WorkflowActionRepo.Save(&domain.WorkflowAction{WorkflowID: wf.ID, ExecutorID: wm.executorID, ExecutionCount: 1, Type: "SCHEDULED", Name: "SCHEDULED", Text: "Scheduled for Execution", DateTime: time.Now()})

		// create an instance of the workflow based on the type
		instance, _ := createWorkflow(wm, wf.WorkflowType)

		slog.InfoContext(ctx, "Add workflow to execution channel", "business_key", wf.BusinessKey, "externalId", wf.ExternalID)
		ptr := instance
		ptr.Setup(&wf)
		wm.queue <- ptr

		slog.InfoContext(ctx, "Running workflow", "business_key", wf.BusinessKey, "externalId", wf.ExternalID)
		// RunWorkflow(wf) // call your workflow runner here
	}

}

// warnUnknownType logs once per type name: the same rows come back on every poll until another node takes them.
func (wm *WorkflowManager) warnUnknownType(ctx context.Context, name string) {
	if wm.unknownTypes == nil {
		wm.unknownTypes = map[string]bool{}
	}
	if wm.unknownTypes[name] {
		return
	}
	wm.unknownTypes[name] = true
	slog.WarnContext(ctx, "Skipping workflows of a type this node has not registered; another node must run them", "workflow_type", name)
}

func createWorkflow(wm *WorkflowManager, name string) (core.Workflow, error) {
	factory, ok := (*wm.WorkflowRegistry)[name]
	if !ok {
		slog.Error("workflow not found", "name", name)
		slog.Error("workflow registry", "registry", *wm.WorkflowRegistry)
		return nil, fmt.Errorf("workflow not found: %s", name)
	}
	return factory(), nil
}

func CreateWorkflowInstance(wm *WorkflowManager, name string) (core.Workflow, error) {
	inst, err := createWorkflow(wm, name)
	if err != nil {
		return nil, err
	}
	return inst, nil
}

func (wm *WorkflowManager) Wakeup() {
	slog.Info("Wakeup Manager called")
	select {
	case wm.wakeup <- struct{}{}:
	default:
	}
}
