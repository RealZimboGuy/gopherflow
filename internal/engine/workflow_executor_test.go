package engine

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/repository"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// MockWorkflowRepo implements WorkflowRepo for testing
type MockWorkflowRepo struct {
	UpdateWorkflowStatusFunc                      func(id int64, status string) error
	UpdateWorkflowStartingTimeFunc                func(id int64) error
	UpdateStateFunc                               func(id int64, state string) error
	SaveWorkflowVariablesFunc                     func(id int64, vars string) error
	WakeParentWorkflowFunc                        func(parentID int64) error
	SaveFunc                                      func(wf *domain.Workflow) (int64, error)
	FindByIDFunc                                  func(id int64) (*domain.Workflow, error)
	UpdateNextActivationSpecificFunc              func(id int64, next time.Time) error
	UpdateNextActivationOffsetFunc                func(id int64, offset string) error
	ClearExecutorIdFunc                           func(id int64) error
	IncrementRetryCounterAndSetNextActivationFunc func(id int64, activation time.Time) error
	FindPendingWorkflowsFunc                      func(size int, executorGroup string) (*[]domain.Workflow, error)
	GetChildrenByParentIDFunc                     func(parentID int64, onlyActive bool) (*[]domain.Workflow, error)
	PendingSignalsFunc                            func(id int64) ([]domain.WorkflowSignal, error)
	ConsumeSignalsFunc                            func(id int64, vars, state string, ids []int64) error
	WakeIfSignalledFunc                           func(id int64) error
	ClaimPendingWorkflowsFunc                     func(executorID int64, executorGroup string, types []string, priority int, limit int, beforeClaim func([]int64)) (*[]domain.Workflow, error)
	MarkWorkflowAsScheduledForExecutionFunc       func(id int64, executorId int64, modified time.Time) bool
	FindStuckWorkflowsFunc                        func(minutesRepair string, executorGroup string, limit int) (*[]domain.Workflow, error)
	LockWorkflowByModifiedFunc                    func(id int64, modified time.Time) bool
	FindHeldByExecutorFunc                        func(executorID int64, cutoff time.Time, limit int) (*[]domain.Workflow, error)
	ReleaseHeldWorkflowFunc                       func(id int64, executorID int64, modified time.Time) bool
}

func (m *MockWorkflowRepo) FindHeldByExecutor(executorID int64, cutoff time.Time, limit int) (*[]domain.Workflow, error) {
	if m.FindHeldByExecutorFunc != nil {
		return m.FindHeldByExecutorFunc(executorID, cutoff, limit)
	}
	return nil, nil
}
func (m *MockWorkflowRepo) ReleaseHeldWorkflow(id int64, executorID int64, modified time.Time) bool {
	if m.ReleaseHeldWorkflowFunc != nil {
		return m.ReleaseHeldWorkflowFunc(id, executorID, modified)
	}
	return false
}

func (m *MockWorkflowRepo) UpdateWorkflowStatus(id int64, status string) error {
	if m.UpdateWorkflowStatusFunc != nil {
		return m.UpdateWorkflowStatusFunc(id, status)
	}
	return nil
}
func (m *MockWorkflowRepo) UpdateWorkflowStartingTime(id int64) error {
	if m.UpdateWorkflowStartingTimeFunc != nil {
		return m.UpdateWorkflowStartingTimeFunc(id)
	}
	return nil
}
func (m *MockWorkflowRepo) UpdateState(id int64, state string) error {
	if m.UpdateStateFunc != nil {
		return m.UpdateStateFunc(id, state)
	}
	return nil
}
func (m *MockWorkflowRepo) SaveWorkflowVariables(id int64, vars string) error {
	if m.SaveWorkflowVariablesFunc != nil {
		return m.SaveWorkflowVariablesFunc(id, vars)
	}
	return nil
}
func (m *MockWorkflowRepo) WakeParentWorkflow(parentID int64) error {
	if m.WakeParentWorkflowFunc != nil {
		return m.WakeParentWorkflowFunc(parentID)
	}
	return nil
}
func (m *MockWorkflowRepo) Save(wf *domain.Workflow) (int64, error) {
	if m.SaveFunc != nil {
		return m.SaveFunc(wf)
	}
	return 1, nil
}
func (m *MockWorkflowRepo) FindByID(id int64) (*domain.Workflow, error) {
	if m.FindByIDFunc != nil {
		return m.FindByIDFunc(id)
	}
	return nil, nil
}
func (m *MockWorkflowRepo) UpdateNextActivationSpecific(id int64, next time.Time) error {
	if m.UpdateNextActivationSpecificFunc != nil {
		return m.UpdateNextActivationSpecificFunc(id, next)
	}
	return nil
}
func (m *MockWorkflowRepo) UpdateNextActivationOffset(id int64, offset string) error {
	if m.UpdateNextActivationOffsetFunc != nil {
		return m.UpdateNextActivationOffsetFunc(id, offset)
	}
	return nil
}
func (m *MockWorkflowRepo) ClearExecutorId(id int64) error {
	if m.ClearExecutorIdFunc != nil {
		return m.ClearExecutorIdFunc(id)
	}
	return nil
}
func (m *MockWorkflowRepo) IncrementRetryCounterAndSetNextActivation(id int64, activation time.Time) error {
	if m.IncrementRetryCounterAndSetNextActivationFunc != nil {
		return m.IncrementRetryCounterAndSetNextActivationFunc(id, activation)
	}
	return nil
}

// Stubs for other interface methods not typically used in basic RunWorkflow tests but required by interface
func (m *MockWorkflowRepo) GetChildrenByParentID(parentID int64, onlyActive bool) (*[]domain.Workflow, error) {
	if m.GetChildrenByParentIDFunc != nil {
		return m.GetChildrenByParentIDFunc(parentID, onlyActive)
	}
	return nil, nil
}
func (m *MockWorkflowRepo) FindPendingWorkflows(size int, executorGroup string) (*[]domain.Workflow, error) {
	if m.FindPendingWorkflowsFunc != nil {
		return m.FindPendingWorkflowsFunc(size, executorGroup)
	}
	return nil, nil
}

func (m *MockWorkflowRepo) SaveSignal(s *domain.WorkflowSignal) (int64, error) { return 1, nil }
func (m *MockWorkflowRepo) PendingSignals(id int64) ([]domain.WorkflowSignal, error) {
	if m.PendingSignalsFunc != nil {
		return m.PendingSignalsFunc(id)
	}
	return nil, nil
}
func (m *MockWorkflowRepo) ConsumeSignals(id int64, vars, state string, ids []int64) error {
	if m.ConsumeSignalsFunc != nil {
		return m.ConsumeSignalsFunc(id, vars, state, ids)
	}
	return nil
}
func (m *MockWorkflowRepo) WakeIfSignalled(id int64) error {
	if m.WakeIfSignalledFunc != nil {
		return m.WakeIfSignalledFunc(id)
	}
	return nil
}

// ClaimPendingWorkflows uses ClaimPendingWorkflowsFunc when set; otherwise it claims the way SQLite does,
// from FindPendingWorkflowsFunc filtered to types, one MarkWorkflowAsScheduledForExecution per row.
func (m *MockWorkflowRepo) ClaimPendingWorkflows(executorID int64, executorGroup string, types []string, priority int, limit int, beforeClaim func([]int64)) (*[]domain.Workflow, error) {
	if m.ClaimPendingWorkflowsFunc != nil {
		return m.ClaimPendingWorkflowsFunc(executorID, executorGroup, types, priority, limit, beforeClaim)
	}
	claimed := []domain.Workflow{}
	pending, err := m.FindPendingWorkflows(limit, executorGroup)
	if err != nil || pending == nil {
		return &claimed, err
	}
	known := map[string]bool{}
	for _, t := range types {
		known[t] = true
	}
	for _, wf := range *pending {
		if !known[wf.WorkflowType] || wf.Priority != priority {
			continue
		}
		if beforeClaim != nil {
			beforeClaim([]int64{wf.ID})
		}
		if m.MarkWorkflowAsScheduledForExecution(wf.ID, executorID, wf.Modified) {
			claimed = append(claimed, wf)
		}
	}
	return &claimed, nil
}
func (m *MockWorkflowRepo) MarkWorkflowAsScheduledForExecution(id int64, executorId int64, modified time.Time) bool {
	if m.MarkWorkflowAsScheduledForExecutionFunc != nil {
		return m.MarkWorkflowAsScheduledForExecutionFunc(id, executorId, modified)
	}
	return true
}
func (m *MockWorkflowRepo) FindStuckWorkflows(minutesRepair string, executorGroup string, limit int) (*[]domain.Workflow, error) {
	if m.FindStuckWorkflowsFunc != nil {
		return m.FindStuckWorkflowsFunc(minutesRepair, executorGroup, limit)
	}
	return nil, nil
}
func (m *MockWorkflowRepo) LockWorkflowByModified(id int64, modified time.Time) bool {
	if m.LockWorkflowByModifiedFunc != nil {
		return m.LockWorkflowByModifiedFunc(id, modified)
	}
	return true
}
func (m *MockWorkflowRepo) SearchWorkflows(req models.SearchWorkflowRequest) (*[]domain.Workflow, error) {
	return nil, nil
}
func (m *MockWorkflowRepo) GetTopExecuting(limit int) (*[]domain.Workflow, error)  { return nil, nil }
func (m *MockWorkflowRepo) GetNextToExecute(limit int) (*[]domain.Workflow, error) { return nil, nil }
func (m *MockWorkflowRepo) GetWorkflowOverview() ([]repository.WorkflowOverviewRow, error) {
	return nil, nil
}
func (m *MockWorkflowRepo) GetDefinitionStateOverview(workflowType string) ([]repository.DefinitionStateRow, error) {
	return nil, nil
}
func (m *MockWorkflowRepo) FindByExternalId(id string) (*domain.Workflow, error)      { return nil, nil }
func (m *MockWorkflowRepo) SaveWorkflowVariablesAndTouch(id int64, vars string) error { return nil }

// MockWorkflowActionRepo
type MockWorkflowActionRepo struct {
	SaveFunc func(a *domain.WorkflowAction) (int64, error)
}

func (m *MockWorkflowActionRepo) Save(a *domain.WorkflowAction) (int64, error) {
	if m.SaveFunc != nil {
		return m.SaveFunc(a)
	}
	return 1, nil
}
func (m *MockWorkflowActionRepo) FindAllByWorkflowID(workflowID int64) (*[]domain.WorkflowAction, error) {
	return nil, nil
}

// MockWorkflow
type MockWorkflow struct {
	core.BaseWorkflow
	WorkflowData domain.Workflow
	ShouldPanic  bool
	ShouldError  bool
}

func (m *MockWorkflow) Description() string {
	return "Mock Workflow"
}
func (m *MockWorkflow) Setup(wf *domain.Workflow) {
	m.WorkflowData = *wf
}
func (m *MockWorkflow) GetWorkflowData() *domain.Workflow {
	return &m.WorkflowData
}
func (m *MockWorkflow) GetStateVariables() map[string]string {
	return map[string]string{}
}
func (m *MockWorkflow) StateTransitions() map[string][]string {
	return map[string][]string{
		string(models.StateStart): {"Step1"},
		"Step1":                   {string(models.StateEnd)},
	}
}
func (m *MockWorkflow) InitialState() string {
	return string(models.StateStart)
}
func (m *MockWorkflow) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{
		{Name: string(models.StateStart), StateType: models.StateStart},
		{Name: "Step1", StateType: models.StateNormal},
		{Name: string(models.StateEnd), StateType: models.StateEnd},
	}
}
func (m *MockWorkflow) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{
		MaxRetryCount:    3,
		RetryIntervalMin: 1 * time.Second,
		RetryIntervalMax: 5 * time.Second,
	}
}

// State Methods
func (m *MockWorkflow) Start(ctx context.Context) (models.NextState, error) {
	return models.NextState{Name: "Step1"}, nil
}
func (m *MockWorkflow) Step1(ctx context.Context) (models.NextState, error) {
	if m.ShouldPanic {
		panic("boom")
	}
	if m.ShouldError {
		return models.NextState{}, errors.New("something went wrong")
	}
	return models.NextState{Name: string(models.StateEnd)}, nil
}
func (m *MockWorkflow) End(ctx context.Context) (models.NextState, error) {
	return models.NextState{}, nil
}

func TestRunWorkflow_Success(t *testing.T) {
	repo := &MockWorkflowRepo{
		UpdateStateFunc: func(id int64, state string) error {
			return nil
		},
		UpdateWorkflowStatusFunc: func(id int64, status string) error {
			return nil
		},
		ClearExecutorIdFunc: func(id int64) error {
			return nil
		},
	}
	actionRepo := &MockWorkflowActionRepo{}

	wf := &MockWorkflow{
		WorkflowData: domain.Workflow{
			ID:    1,
			State: string(models.StateStart),
		},
	}

	RunWorkflow(context.Background(), wf, repo, actionRepo, 1, "worker1", nil)

	// Verify expected state transitions were called (conceptually covered by mocks not erroring)
}

func TestRunWorkflow_PanicRecovery(t *testing.T) {
	repo := &MockWorkflowRepo{
		UpdateWorkflowStatusFunc: func(id int64, status string) error {
			if status == "ERROR" {
				return nil
			}
			return nil
		},
	}
	actionRepo := &MockWorkflowActionRepo{}

	wf := &MockWorkflow{
		WorkflowData: domain.Workflow{
			ID:    1,
			State: "Step1",
		},
		ShouldPanic: true,
	}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("RunWorkflow should have recovered internally but panicked with: %v", r)
		}
	}()

	RunWorkflow(context.Background(), wf, repo, actionRepo, 1, "worker1", nil)
}

func TestRunWorkflow_RetryLogic(t *testing.T) {
	retryCalled := false
	repo := &MockWorkflowRepo{
		IncrementRetryCounterAndSetNextActivationFunc: func(id int64, activation time.Time) error {
			retryCalled = true
			return nil
		},
	}
	actionRepo := &MockWorkflowActionRepo{}

	wf := &MockWorkflow{
		WorkflowData: domain.Workflow{
			ID:    1,
			State: "Step1",
		},
		ShouldError: true,
	}

	RunWorkflow(context.Background(), wf, repo, actionRepo, 1, "worker1", nil)

	if !retryCalled {
		t.Error("Expected increment retry counter to be called")
	}
}

func (m *MockWorkflowRepo) FindExecutingByExecutors(_ []int64, _ int) (*[]domain.Workflow, error) {
	return nil, nil
}
func (m *MockWorkflowRepo) GetOverdueSummary(int) (int, sql.NullTime, error) {
	return 0, sql.NullTime{}, nil
}

func TestRunWorkflowCountsRun(t *testing.T) {
	stats := NewStatsCollector()
	wf := &MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: string(models.StateStart)}}
	RunWorkflow(context.Background(), wf, &MockWorkflowRepo{}, &MockWorkflowActionRepo{}, 1, "w", stats)

	if stats.Busy() != 0 {
		t.Errorf("Busy() = %d, want 0", stats.Busy())
	}
	s := stats.Snapshot()
	if s.RunsFinished != 1 || s.Errors != 0 {
		t.Errorf("Snapshot() = %+v, want RunsFinished 1 and Errors 0", s)
	}
}

func TestRunWorkflowCountsErrorAndRetry(t *testing.T) {
	stats := NewStatsCollector()
	wf := &MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: "Step1"}, ShouldError: true}
	RunWorkflow(context.Background(), wf, &MockWorkflowRepo{}, &MockWorkflowActionRepo{}, 1, "w", stats)

	if stats.Busy() != 0 {
		t.Errorf("Busy() = %d, want 0", stats.Busy())
	}
	s := stats.Snapshot()
	if s.Errors != 1 || s.Retries != 1 || s.RunsFinished != 1 {
		t.Errorf("Snapshot() = %+v, want Errors 1, Retries 1, RunsFinished 1", s)
	}
}

func TestRunWorkflowCountsPanic(t *testing.T) {
	stats := NewStatsCollector()
	wf := &MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: "Step1"}, ShouldPanic: true}
	RunWorkflow(context.Background(), wf, &MockWorkflowRepo{}, &MockWorkflowActionRepo{}, 1, "w", stats)

	if stats.Busy() != 0 {
		t.Errorf("Busy() = %d, want 0", stats.Busy())
	}
	s := stats.Snapshot()
	if s.Errors != 1 || s.RunsFinished != 1 {
		t.Errorf("Snapshot() = %+v, want Errors 1, RunsFinished 1", s)
	}
}

// nilOnErrorWorkflow returns (nil, err) from a state, the usual Go shape for a failure.
type nilOnErrorWorkflow struct {
	MockWorkflow
}

func (m *nilOnErrorWorkflow) Step1(ctx context.Context) (*models.NextState, error) {
	return nil, errors.New("something went wrong")
}

func TestRunWorkflow_NilNextStateWithErrorIsRetried(t *testing.T) {
	retryCalled := false
	var statuses []string
	repo := &MockWorkflowRepo{
		IncrementRetryCounterAndSetNextActivationFunc: func(id int64, activation time.Time) error {
			retryCalled = true
			return nil
		},
		UpdateWorkflowStatusFunc: func(id int64, status string) error {
			statuses = append(statuses, status)
			return nil
		},
	}

	wf := &nilOnErrorWorkflow{MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: "Step1"}}}

	RunWorkflow(context.Background(), wf, repo, &MockWorkflowActionRepo{}, 1, "worker1", nil)

	if !retryCalled {
		t.Error("a state returning (nil, err) was not scheduled for a retry")
	}
	for _, s := range statuses {
		if s == "ERROR" {
			t.Error("a state returning (nil, err) put the workflow in ERROR; want a retry")
		}
	}
}

// badOffsetWorkflow returns an offset nobody can read from Step1.
type badOffsetWorkflow struct{ MockWorkflow }

func (m *badOffsetWorkflow) Step1(ctx context.Context) (models.NextState, error) {
	return models.NextState{Name: string(models.StateEnd), NextExecutionOffset: "1 fortnight"}, nil
}

func TestInvalidOffsetMarksError(t *testing.T) {
	var statuses, states []string
	repo := &MockWorkflowRepo{
		UpdateWorkflowStatusFunc: func(id int64, status string) error { statuses = append(statuses, status); return nil },
		UpdateStateFunc:          func(id int64, state string) error { states = append(states, state); return nil },
	}
	var errorTexts []string
	actionRepo := &MockWorkflowActionRepo{SaveFunc: func(a *domain.WorkflowAction) (int64, error) {
		if a.Type == "ERROR" {
			errorTexts = append(errorTexts, a.Text)
		}
		return 1, nil
	}}
	wf := &badOffsetWorkflow{MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: "Step1"}}}

	RunWorkflow(context.Background(), wf, repo, actionRepo, 1, "worker1", nil)

	if len(statuses) == 0 || statuses[len(statuses)-1] != "ERROR" {
		t.Fatalf("statuses = %v, want last ERROR", statuses)
	}
	for _, s := range states {
		if s == string(models.StateEnd) {
			t.Fatalf("workflow moved to %s despite an unreadable offset", s)
		}
	}
	found := false
	for _, txt := range errorTexts {
		if strings.Contains(txt, `invalid NextExecutionOffset "1 fortnight"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no ERROR action naming the offset; got %v", errorTexts)
	}
}

// childOf returns a workflow whose parent is 99, in state Step1.
func childOf(m MockWorkflow) *MockWorkflow {
	m.WorkflowData = domain.Workflow{ID: 5, State: "Step1", ParentWorkflowID: sql.NullInt64{Int64: 99, Valid: true}}
	return &m
}

func wakeRecorder() (*MockWorkflowRepo, *[]int64) {
	woken := &[]int64{}
	return &MockWorkflowRepo{WakeParentWorkflowFunc: func(id int64) error { *woken = append(*woken, id); return nil }}, woken
}

func TestFinishedChildWakesParent(t *testing.T) {
	repo, woken := wakeRecorder()
	RunWorkflow(context.Background(), childOf(MockWorkflow{}), repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(*woken) != 1 || (*woken)[0] != 99 {
		t.Errorf("woken = %v, want [99]", *woken)
	}
}

func TestPanickedChildWakesParent(t *testing.T) {
	repo, woken := wakeRecorder()
	RunWorkflow(context.Background(), childOf(MockWorkflow{ShouldPanic: true}), repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(*woken) != 1 || (*woken)[0] != 99 {
		t.Errorf("woken = %v, want [99]", *woken)
	}
}

func TestFailedChildWakesParent(t *testing.T) {
	repo, woken := wakeRecorder()
	child := childOf(MockWorkflow{ShouldError: true})
	child.WorkflowData.RetryCount = 10 // past MaxRetryCount 3: this error fails the workflow
	RunWorkflow(context.Background(), child, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(*woken) != 1 || (*woken)[0] != 99 {
		t.Errorf("woken = %v, want [99]", *woken)
	}
}

func TestRetriedChildDoesNotWakeParent(t *testing.T) {
	repo, woken := wakeRecorder()
	RunWorkflow(context.Background(), childOf(MockWorkflow{ShouldError: true}), repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(*woken) != 0 {
		t.Errorf("woken = %v, want none (the child will retry)", *woken)
	}
}

func TestTopLevelWorkflowWakesNobody(t *testing.T) {
	repo, woken := wakeRecorder()
	RunWorkflow(context.Background(), &MockWorkflow{WorkflowData: domain.Workflow{ID: 5, State: "Step1"}}, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(*woken) != 0 {
		t.Errorf("woken = %v, want none", *woken)
	}
}

// waitingParent goes Step1 -> Step1 with an offset, like a parent waiting for its children.
type waitingParent struct{ MockWorkflow }

func (p *waitingParent) StateTransitions() map[string][]string {
	return map[string][]string{"Step1": {"Step1", string(models.StateEnd)}}
}
func (p *waitingParent) Step1(ctx context.Context) (models.NextState, error) {
	return models.NextState{Name: "Step1", NextExecutionOffset: "1 hour"}, nil
}

// A child that ends while its parent is running cannot wake it (the parent is not IN_PROGRESS yet). The parent
// notices at the end of its run and wakes itself.
func TestParentWakesItselfWhenAChildEndedDuringItsRun(t *testing.T) {
	calls := 0
	var woken []int64
	repo := &MockWorkflowRepo{
		GetChildrenByParentIDFunc: func(parentID int64, onlyActive bool) (*[]domain.Workflow, error) {
			calls++
			if calls == 1 { // loaded at the start of the run
				return &[]domain.Workflow{{ID: 6, Status: "IN_PROGRESS"}}, nil
			}
			return &[]domain.Workflow{{ID: 6, Status: "FINISHED"}}, nil
		},
		WakeParentWorkflowFunc: func(id int64) error { woken = append(woken, id); return nil },
	}
	p := &waitingParent{MockWorkflow{WorkflowData: domain.Workflow{ID: 7, State: "Step1"}}}
	RunWorkflow(context.Background(), p, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(woken) != 1 || woken[0] != 7 {
		t.Errorf("woken = %v, want [7]", woken)
	}
}

func TestParentStaysAsleepWhenNoChildEnded(t *testing.T) {
	var woken []int64
	repo := &MockWorkflowRepo{
		GetChildrenByParentIDFunc: func(int64, bool) (*[]domain.Workflow, error) {
			return &[]domain.Workflow{{ID: 6, Status: "IN_PROGRESS"}}, nil
		},
		WakeParentWorkflowFunc: func(id int64) error { woken = append(woken, id); return nil },
	}
	p := &waitingParent{MockWorkflow{WorkflowData: domain.Workflow{ID: 7, State: "Step1"}}}
	RunWorkflow(context.Background(), p, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(woken) != 0 {
		t.Errorf("woken = %v, want none", woken)
	}
}

// stateEcho records the workflow's in-memory state when Step1 runs.
type stateEcho struct {
	MockWorkflow
	seen string
}

func (e *stateEcho) Step1(ctx context.Context) (models.NextState, error) {
	e.seen = e.WorkflowData.State
	return models.NextState{Name: string(models.StateEnd)}, nil
}

// A state reached within the same run sees itself as the workflow's current state.
func TestInMemoryStateFollowsTransitions(t *testing.T) {
	e := &stateEcho{MockWorkflow: MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: string(models.StateStart)}}}
	RunWorkflow(context.Background(), e, &MockWorkflowRepo{}, &MockWorkflowActionRepo{}, 1, "w", nil)
	if e.seen != "Step1" {
		t.Errorf("state seen in Step1 = %q, want Step1", e.seen)
	}
}

// fanIn spawns a child in Spawn with no offset (so Wait runs in the same run) and waits for it in Wait.
type fanIn struct {
	core.BaseWorkflow
	waitResult string
}

func (f *fanIn) Description() string                  { return "fan-in" }
func (f *fanIn) InitialState() string                 { return "Spawn" }
func (f *fanIn) GetWorkflowData() *domain.Workflow    { return f.WorkflowState }
func (f *fanIn) GetStateVariables() map[string]string { return f.StateVariables }
func (f *fanIn) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 1, RetryIntervalMin: time.Second, RetryIntervalMax: time.Second}
}
func (f *fanIn) StateTransitions() map[string][]string {
	return map[string][]string{"Spawn": {"Wait"}, "Wait": {"Wait", "Done"}}
}
func (f *fanIn) GetAllStates() []models.WorkflowState {
	return []models.WorkflowState{{Name: "Spawn", StateType: models.StateStart}, {Name: "Wait", StateType: models.StateNormal}, {Name: "Done", StateType: models.StateEnd}}
}
func (f *fanIn) Spawn(ctx context.Context) (*models.NextState, error) {
	return &models.NextState{Name: "Wait", ChildWorkflows: []models.ChildWorkflowRequest{{WorkflowType: "MockWorkflow", BusinessKey: "c"}}}, nil
}
func (f *fanIn) Wait(ctx context.Context) (*models.NextState, error) {
	ns := f.WaitForChildren("Done", "", "1 hour")
	f.waitResult = ns.Name
	return ns, nil
}

// repoWithChildren stores saved children and returns them from GetChildrenByParentID.
func repoWithChildren() *MockWorkflowRepo {
	var children []domain.Workflow
	repo := &MockWorkflowRepo{}
	repo.SaveFunc = func(wf *domain.Workflow) (int64, error) {
		wf.ID = int64(100 + len(children))
		children = append(children, *wf)
		return wf.ID, nil
	}
	repo.FindByIDFunc = func(id int64) (*domain.Workflow, error) {
		for i := range children {
			if children[i].ID == id {
				return &children[i], nil
			}
		}
		return nil, sql.ErrNoRows
	}
	repo.GetChildrenByParentIDFunc = func(int64, bool) (*[]domain.Workflow, error) {
		out := append([]domain.Workflow{}, children...)
		return &out, nil
	}
	return repo
}

// A wait state reached in the same run as the spawn must see the new children, not the empty list loaded at
// the start of the run.
func TestWaitForChildrenSeesChildrenSpawnedInSameRun(t *testing.T) {
	f := &fanIn{}
	f.Setup(&domain.Workflow{ID: 7, State: "Spawn"})
	RunWorkflow(context.Background(), f, repoWithChildren(), &MockWorkflowActionRepo{}, 1, "w", nil)
	if f.waitResult != "Wait" {
		t.Errorf("WaitForChildren moved to %q with a child still NEW; want to stay in Wait", f.waitResult)
	}
}

// A workflow stored without a state (as the executor creates children) starts in its initial state, and
// that state must see itself as the current one.
func TestFirstRunWithoutStoredStateSeesInitialState(t *testing.T) {
	s := &startEcho{MockWorkflow: MockWorkflow{WorkflowData: domain.Workflow{ID: 1}}}
	RunWorkflow(context.Background(), s, &MockWorkflowRepo{}, &MockWorkflowActionRepo{}, 1, "w", nil)
	if s.startSeen != string(models.StateStart) {
		t.Errorf("state seen in the initial state = %q, want %q", s.startSeen, models.StateStart)
	}
}

// startEcho records the workflow's in-memory state when its initial state runs.
type startEcho struct {
	MockWorkflow
	startSeen string
}

func (s *startEcho) Start(ctx context.Context) (models.NextState, error) {
	s.startSeen = s.WorkflowData.State
	return models.NextState{Name: "Step1"}, nil
}

// A child takes its parent's executor group and priority, not the node's group.
func TestChildInheritsParentPriorityAndGroup(t *testing.T) {
	t.Setenv("GFLOW_ENGINE_EXECUTOR_GROUP", "default")
	var saved []domain.Workflow
	repo := repoWithChildren()
	inner := repo.SaveFunc
	repo.SaveFunc = func(wf *domain.Workflow) (int64, error) {
		saved = append(saved, *wf)
		return inner(wf)
	}
	f := &fanIn{}
	f.Setup(&domain.Workflow{ID: 7, State: "Spawn", ExecutorGroup: "batch", Priority: models.PriorityLow})
	RunWorkflow(context.Background(), f, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(saved) != 1 {
		t.Fatalf("saved %d children, want 1", len(saved))
	}
	if saved[0].ExecutorGroup != "batch" || saved[0].Priority != models.PriorityLow {
		t.Errorf("child group %q priority %d; want batch and low", saved[0].ExecutorGroup, saved[0].Priority)
	}
}

// laterWF schedules its next step at a specific time.
type laterWF struct{ MockWorkflow }

func (l *laterWF) Start(ctx context.Context) (models.NextState, error) {
	return models.NextState{Name: "Step1", NextExecution: time.Now().Add(time.Hour)}, nil
}

// A specific next activation is logged as a plain timestamp, without Go's monotonic clock reading.
func TestScheduleActivationTextIsPlainTimestamp(t *testing.T) {
	var actions []domain.WorkflowAction
	actRepo := &MockWorkflowActionRepo{SaveFunc: func(a *domain.WorkflowAction) (int64, error) {
		actions = append(actions, *a)
		return 1, nil
	}}
	wf := &laterWF{MockWorkflow: MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: string(models.StateStart)}}}
	RunWorkflow(context.Background(), wf, &MockWorkflowRepo{}, actRepo, 1, "w", nil)
	for _, a := range actions {
		if a.Type == "SCHEDULE_ACTIVATION" {
			if strings.Contains(a.Text, "m=") {
				t.Errorf("activation text %q carries the monotonic clock", a.Text)
			}
			if _, err := time.Parse("2006-01-02 15:04:05 -0700 MST", a.Text); err != nil {
				t.Errorf("activation text %q is not a plain timestamp: %v", a.Text, err)
			}
			return
		}
	}
	t.Fatal("no SCHEDULE_ACTIVATION action written")
}
