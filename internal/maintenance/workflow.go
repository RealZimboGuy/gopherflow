// Package maintenance holds the built-in workflow that archives finished
// workflows, deletes old archived ones and trims oversized action histories.
package maintenance

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

const (
	runBudget      = 60 * time.Second
	catchUpDelay   = time.Minute
	trimWorkflows  = 100
	duplicateFmt   = "Duplicate of workflow %d, finishing"
	noActionsLabel = "No actions"
)

// Workflow is the maintenance workflow. It never writes to StateVariables.
type Workflow struct {
	core.BaseWorkflow
	repo          engine.ArchiveRepo
	clock         core.Clock
	executorGroup string
}

// NewFactory returns a registry factory for the maintenance workflow.
func NewFactory(repo engine.ArchiveRepo, clock core.Clock, executorGroup string) func() core.Workflow {
	return func() core.Workflow {
		return &Workflow{repo: repo, clock: clock, executorGroup: executorGroup}
	}
}

func (w *Workflow) Setup(wf *domain.Workflow)            { w.BaseWorkflow.Setup(wf) }
func (w *Workflow) GetWorkflowData() *domain.Workflow    { return w.WorkflowState }
func (w *Workflow) GetStateVariables() map[string]string { return w.StateVariables }
func (w *Workflow) InitialState() string                 { return StateInit }
func (w *Workflow) Description() string {
	return "Built-in maintenance: archives finished workflows, deletes old archived workflows and trims long action histories"
}

func (w *Workflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{
		MaxRetryCount:    10,
		RetryIntervalMin: time.Second * 10,
		RetryIntervalMax: time.Minute * 60,
	}
}

func (w *Workflow) StateTransitions() map[string][]string {
	return map[string][]string{
		StateInit:     {StateMaintain},
		StateMaintain: {StateMaintain, StateFinish},
	}
}

func (w *Workflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{
		{Name: StateInit, StateType: models.StateStart},
		{Name: StateMaintain, StateType: models.StateNormal},
		{Name: StateFinish, StateType: models.StateEnd},
	}
}

// Init runs at once but only schedules the first Maintain run one run interval ahead, so an
// operator has time to adjust the state variables before anything is archived or trimmed.
func (w *Workflow) Init(ctx context.Context) (*models.NextState, error) {
	cfg := ParseConfig(w.StateVariables)
	first := w.clock.Now().Add(time.Duration(cfg.RunIntervalMinutes) * time.Minute)
	return &models.NextState{
		Name:          StateMaintain,
		NextExecution: first,
		ActionLog:     "First maintenance run scheduled for " + first.Format(time.RFC3339),
	}, nil
}

// Maintain runs one pass and reschedules itself. Repository failures are
// reported in the action log, never returned, so the schedule is not disturbed
// by the engine's retry handling.
func (w *Workflow) Maintain(ctx context.Context) (*models.NextState, error) {
	ownID := w.WorkflowState.ID
	var lookupErr error
	id, found, err := w.repo.LowestLiveID(WorkflowType, w.WorkflowState.ExternalID)
	if err != nil {
		lookupErr = err
	} else if found && id < ownID {
		return &models.NextState{Name: StateFinish, ActionLog: fmt.Sprintf(duplicateFmt, id)}, nil
	}

	cfg := ParseConfig(w.StateVariables)
	start := w.clock.Now()
	outOfBudget := func() bool { return w.clock.Now().Sub(start) >= runBudget }
	// stop reports whether the loops must stop and whether that leaves work behind.
	stop := func() bool { return ctx.Err() != nil || outOfBudget() }

	var archived, deleted int
	var trimmed int64
	var runErr error
	remaining := false

	// loop calls fn until it returns 0 or fails; a stop leaves remaining work.
	loop := func(fn func() (int, error), total *int) {
		for runErr == nil {
			if stop() {
				remaining = true
				return
			}
			n, err := fn()
			*total += n
			if err != nil {
				runErr = err
				return
			}
			if n == 0 {
				return
			}
		}
	}

	if cfg.DeleteArchivedAfterDays > 0 {
		cutoff := start.Add(-time.Duration(cfg.DeleteArchivedAfterDays) * 24 * time.Hour)
		loop(func() (int, error) { return w.repo.DeleteArchivedBatch(w.executorGroup, cutoff, cfg.BatchSize) }, &deleted)
	}
	if cfg.ArchiveAfterDays > 0 && runErr == nil && !remaining {
		cutoff := start.Add(-time.Duration(cfg.ArchiveAfterDays) * 24 * time.Hour)
		loop(func() (int, error) { return w.repo.ArchiveBatch(w.executorGroup, cutoff, cfg.BatchSize) }, &archived)
	}
	if cfg.MaxActionsPerWorkflow > 0 && runErr == nil && !remaining && ctx.Err() == nil && outOfBudget() {
		remaining = true // trim skipped for time; come back soon
	}
	if cfg.MaxActionsPerWorkflow > 0 && runErr == nil && !remaining && !stop() {
		n, err := w.repo.TrimActions(w.executorGroup, cfg.MaxActionsPerWorkflow, trimWorkflows)
		trimmed = n
		if err != nil {
			runErr = err
		}
	}

	var parts []string
	if archived > 0 {
		parts = append(parts, fmt.Sprintf("Archived:%d", archived))
	}
	if deleted > 0 {
		parts = append(parts, fmt.Sprintf("Deleted archived:%d", deleted))
	}
	if trimmed > 0 {
		parts = append(parts, fmt.Sprintf("Trimmed actions:%d", trimmed))
	}
	if len(cfg.Problems) > 0 {
		parts = append(parts, "Problems: "+strings.Join(cfg.Problems, "; "))
	}
	if lookupErr != nil {
		parts = append(parts, "Error: "+lookupErr.Error())
	}
	if runErr != nil {
		parts = append(parts, "Error: "+runErr.Error())
	}
	log := noActionsLabel
	if len(parts) > 0 {
		log = strings.Join(parts, " ")
	}

	next := w.clock.Now().Add(time.Duration(cfg.RunIntervalMinutes) * time.Minute)
	if remaining {
		next = w.clock.Now().Add(catchUpDelay)
	}
	return &models.NextState{Name: StateMaintain, ActionLog: log, NextExecution: next}, nil
}
