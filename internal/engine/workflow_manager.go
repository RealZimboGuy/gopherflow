package engine

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reflect"
	"sort"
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

	inFlightMu  sync.Mutex
	inFlight    map[int64]struct{} // workflows this node has claimed and not yet finished running
	lowInFlight map[int64]struct{} // the low-priority ones among inFlight; bounded by lowPriorityCap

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

// OverdueSummary returns how many normal-priority workflows are past their activation time and the oldest
// such time. A low-priority backlog is expected to wait and is reported by LowWaitingSummary instead.
func (wm *WorkflowManager) OverdueSummary() (int, sql.NullTime, error) {
	return wm.WorkflowRepo.GetOverdueSummary(models.PriorityNormal)
}

// LowWaitingSummary returns how many low-priority workflows are due but not yet picked up, and the oldest
// activation time among them.
func (wm *WorkflowManager) LowWaitingSummary() (int, sql.NullTime, error) {
	return wm.WorkflowRepo.GetOverdueSummary(models.PriorityLow)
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
	workers := config.GetSystemSettingInteger(config.ENGINE_EXECUTOR_SIZE)
	lowPercent := config.GetSystemSettingInteger(config.ENGINE_LOW_PRIORITY_MAX_PERCENT)
	if lowPercent < 0 || lowPercent > 100 {
		slog.Warn("GFLOW_ENGINE_LOW_PRIORITY_MAX_PERCENT is outside 0-100 and is clamped", "value", lowPercent)
	}
	slog.Info("Starting workflow engine", "workers", workers, "queue_size", queueSize,
		"low_priority_max_percent", lowPercent, "low_priority_cap", lowPriorityCap(workers, lowPercent))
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

	limit := config.GetSystemSettingInteger(config.ENGINE_BATCH_SIZE)
	if free := cap(wm.queue) - len(wm.queue); free < limit {
		limit = free
	}
	if limit <= 0 {
		slog.Warn("workflow queue full, skipping pollAndRunWorkflows, possibly stuck workflows or long running workflows")
		return
	}

	// Normal work is claimed first. Low-priority work gets only the slots left over, and never more than
	// its cap of queued plus running workflows, so online work always keeps the rest of the workers.
	normal := wm.claim(ctx, models.PriorityNormal, limit)
	free := limit - normal
	lowCap := lowPriorityCap(config.GetSystemSettingInteger(config.ENGINE_EXECUTOR_SIZE),
		config.GetSystemSettingInteger(config.ENGINE_LOW_PRIORITY_MAX_PERCENT))
	if lowCap >= 0 {
		if room := lowCap - wm.lowHeld(); room < free {
			free = room
		}
	}
	if free > 0 {
		wm.claim(ctx, models.PriorityLow, free)
	}
}

// claim claims up to limit due workflows of the given priority and queues them, returning how many it
// queued. Only types this node has code for are claimed, so a node never takes (or is blocked by) work
// another node must run. Each id is held before its claim is written, so the orphan check never sees a
// claimed row it does not know about.
func (wm *WorkflowManager) claim(ctx context.Context, priority int, limit int) int {
	var offered []int64
	workflows, err := wm.WorkflowRepo.ClaimPendingWorkflows(wm.executorID, config.GetSystemSettingString(config.ENGINE_EXECUTOR_GROUP),
		wm.registeredTypes(), priority, limit, func(ids []int64) {
			for _, id := range ids {
				wm.hold(id)
				if priority == models.PriorityLow {
					wm.markLow(id)
				}
			}
			offered = append(offered, ids...)
		})
	claimed := map[int64]bool{}
	if err == nil {
		for _, wf := range *workflows {
			claimed[wf.ID] = true
		}
	}
	for _, id := range offered {
		if !claimed[id] {
			// Normal with several nodes: another one claimed it first. Nothing is written to the
			// workflow's history, which would cost an insert per lost claim.
			wm.unhold(id)
		}
	}
	if err != nil {
		slog.Error("Error claiming workflows", "error", err, "priority", models.PriorityName(priority))
		return 0
	}

	for _, wf := range *workflows {
		slog.InfoContext(ctx, "Claimed workflow for execution", "business_key", wf.BusinessKey, "externalId", wf.ExternalID)
		_, _ = wm.WorkflowActionRepo.Save(&domain.WorkflowAction{WorkflowID: wf.ID, ExecutorID: wm.executorID, ExecutionCount: 1, Type: "SCHEDULED", Name: "SCHEDULED", Text: "Scheduled for Execution", DateTime: time.Now()})

		instance, _ := createWorkflow(wm, wf.WorkflowType)
		instance.Setup(&wf)
		wm.queue <- instance
	}
	return len(*workflows)
}

// lowPriorityCap is how many low-priority workflows a node with the given number of workers may hold
// (queued or running) at percent: the share rounded down, but at least 1 when percent is above 0. -1 means
// no cap (percent 100 or more); percent 0 or below means none.
func lowPriorityCap(workers, percent int) int {
	switch {
	case percent >= 100:
		return -1
	case percent <= 0 || workers <= 0:
		return 0
	}
	return max(1, workers*percent/100)
}

// registeredTypes returns the workflow type names this node can run, sorted.
func (wm *WorkflowManager) registeredTypes() []string {
	if wm.WorkflowRegistry == nil {
		return nil
	}
	types := make([]string, 0, len(*wm.WorkflowRegistry))
	for name := range *wm.WorkflowRegistry {
		types = append(types, name)
	}
	sort.Strings(types)
	return types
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
