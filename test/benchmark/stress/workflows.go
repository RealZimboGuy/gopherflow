// Package stress holds the workflow types used by the stress harness in
// test/benchmark. Every state execution writes one row to a side table (the
// ledger) over its own connection, so the harness can tell exactly how many
// times each state of each workflow really ran, whatever the engine recorded.
package stress

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// Workflow type names.
const (
	TypeQuick      = "StressQuick"
	TypeResched    = "StressResched"
	TypeFlakyNil   = "StressFlakyNil"
	TypeFlakyVal   = "StressFlakyVal"
	TypeAlwaysFail = "StressAlwaysFail"
	TypePanic      = "StressPanic"
	TypeParent     = "StressParent"
	TypeChild      = "StressChild"
	TypeSlow       = "StressSlow"
)

// State names shared by the types.
const (
	StInit   = "Init"
	StWork   = "Work"
	StTick   = "Tick"
	StSpawn  = "Spawn"
	StWait   = "Wait"
	StDone   = "Done"
	StParked = "Parked"
)

// Fixed numbers the harness checks against.
const (
	ReschedTicks       = 5
	FlakyFailures      = 2
	AlwaysFailMaxRetry = 2
	ChildrenPerParent  = 3
)

// LedgerDDL creates the side table.
const LedgerDDL = `CREATE TABLE IF NOT EXISTS stress_ledger (
	id BIGSERIAL PRIMARY KEY,
	workflow_id BIGINT NOT NULL,
	state TEXT NOT NULL,
	node TEXT NOT NULL,
	at TIMESTAMPTZ NOT NULL DEFAULT now()
)`

// Env is what every workflow instance needs from the node that runs it.
type Env struct {
	Ledger *sql.DB
	Node   string
}

type base struct {
	core.BaseWorkflow
	env *Env
}

func (b *base) GetWorkflowData() *domain.Workflow    { return b.WorkflowState }
func (b *base) GetStateVariables() map[string]string { return b.StateVariables }
func (b *base) InitialState() string                 { return StInit }
func (b *base) Description() string                  { return "stress harness workflow" }
func (b *base) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: 5, RetryIntervalMin: 200 * time.Millisecond, RetryIntervalMax: 500 * time.Millisecond}
}

// record writes the ledger row for one state execution. The ledger is the
// harness's ground truth, so a state that cannot record itself panics loudly
// instead of pretending it did not run.
func (b *base) record(state string) {
	var err error
	for i := 0; i < 5; i++ {
		_, err = b.env.Ledger.Exec(`INSERT INTO stress_ledger (workflow_id, state, node) VALUES ($1, $2, $3)`,
			b.WorkflowState.ID, state, b.env.Node)
		if err == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	panic(fmt.Sprintf("stress ledger write failed: %v", err))
}

func (b *base) intVar(key string) int {
	n, _ := strconv.Atoi(b.StateVariables[key])
	return n
}

func states(normal []string, end ...string) []models.WorkflowState {
	out := []models.WorkflowState{{Name: StInit, StateType: models.StateStart}}
	for _, n := range normal {
		out = append(out, models.WorkflowState{Name: n, StateType: models.StateNormal})
	}
	for _, n := range end {
		out = append(out, models.WorkflowState{Name: n, StateType: models.StateEnd})
	}
	return out
}

// ---- Quick: Init -> Work -> Done -------------------------------------------

type Quick struct{ base }

func (w *Quick) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *Quick) GetAllStates() []models.WorkflowState { return states([]string{StWork}, StDone) }
func (w *Quick) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *Quick) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	w.StateVariables["worked"] = "1"
	return &models.NextState{Name: StDone}, nil
}

// ---- Resched: Init -> Tick (x5, sleeping between) -> Done -------------------

type Resched struct{ base }

func (w *Resched) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StTick}, StTick: {StTick, StDone}}
}
func (w *Resched) GetAllStates() []models.WorkflowState { return states([]string{StTick}, StDone) }
func (w *Resched) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StTick}, nil
}
func (w *Resched) Tick(ctx context.Context) (*models.NextState, error) {
	w.record(StTick)
	n := w.intVar("n")
	if n >= ReschedTicks {
		return &models.NextState{Name: StDone}, nil
	}
	w.StateVariables["n"] = strconv.Itoa(n + 1)
	if n%2 == 0 {
		return &models.NextState{Name: StTick, NextExecution: time.Now().Add(100 * time.Millisecond)}, nil
	}
	return &models.NextState{Name: StTick, NextExecutionOffset: "100 milliseconds"}, nil
}

// ---- Flaky: Work fails twice, then succeeds ---------------------------------
// FlakyNil returns (nil, err), the usual Go shape. FlakyVal returns a state
// alongside the error.

type FlakyNil struct{ base }

func (w *FlakyNil) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *FlakyNil) GetAllStates() []models.WorkflowState { return states([]string{StWork}, StDone) }
func (w *FlakyNil) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *FlakyNil) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	n := w.intVar("attempts") + 1
	w.StateVariables["attempts"] = strconv.Itoa(n)
	if n <= FlakyFailures {
		return nil, errors.New("flaky failure")
	}
	return &models.NextState{Name: StDone}, nil
}

type FlakyVal struct{ base }

func (w *FlakyVal) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *FlakyVal) GetAllStates() []models.WorkflowState { return states([]string{StWork}, StDone) }
func (w *FlakyVal) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *FlakyVal) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	n := w.intVar("attempts") + 1
	w.StateVariables["attempts"] = strconv.Itoa(n)
	if n <= FlakyFailures {
		return &models.NextState{Name: StWork}, errors.New("flaky failure")
	}
	return &models.NextState{Name: StDone}, nil
}

// ---- AlwaysFail: Work always errors, ends FAILED ----------------------------

type AlwaysFail struct{ base }

func (w *AlwaysFail) GetRetryConfig() models.RetryConfig {
	return models.RetryConfig{MaxRetryCount: AlwaysFailMaxRetry, RetryIntervalMin: 100 * time.Millisecond, RetryIntervalMax: 200 * time.Millisecond}
}
func (w *AlwaysFail) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *AlwaysFail) GetAllStates() []models.WorkflowState { return states([]string{StWork}, StDone) }
func (w *AlwaysFail) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *AlwaysFail) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	return &models.NextState{Name: StWork}, errors.New("always fails")
}

// ---- Panic: Work panics, ends ERROR -----------------------------------------

type Panic struct{ base }

func (w *Panic) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *Panic) GetAllStates() []models.WorkflowState { return states([]string{StWork}, StDone) }
func (w *Panic) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *Panic) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	panic("stress panic")
}

// ---- Parent / Child ---------------------------------------------------------
// The parent spawns three children and sleeps for ten minutes; only a wake from
// a child gets it moving again inside a test run. A child wakes its parent on
// its last transition.

type Parent struct{ base }

func (w *Parent) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StSpawn}, StSpawn: {StWait}, StWait: {StWait, StDone}}
}
func (w *Parent) GetAllStates() []models.WorkflowState {
	return states([]string{StSpawn, StWait}, StDone)
}
func (w *Parent) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StSpawn}, nil
}
func (w *Parent) Spawn(ctx context.Context) (*models.NextState, error) {
	w.record(StSpawn)
	var kids []models.ChildWorkflowRequest
	for i := 0; i < ChildrenPerParent; i++ {
		kids = append(kids, models.ChildWorkflowRequest{
			WorkflowType: TypeChild,
			BusinessKey:  fmt.Sprintf("child-of-%d", w.WorkflowState.ID),
			ExternalId:   fmt.Sprintf("child-%d-%d", w.WorkflowState.ID, i),
		})
	}
	return &models.NextState{Name: StWait, ChildWorkflows: kids, NextExecution: time.Now().Add(10 * time.Minute)}, nil
}
func (w *Parent) Wait(ctx context.Context) (*models.NextState, error) {
	w.record(StWait)
	done := 0
	for _, c := range w.ChildWorkflows {
		if c.State == StDone {
			done++
			if c.Status != "FINISHED" {
				// Woken by a child that is in its end state but not yet marked FINISHED.
				w.StateVariables["sawUnfinishedDoneChild"] = "1"
			}
		}
	}
	w.StateVariables["wakes"] = strconv.Itoa(w.intVar("wakes") + 1)
	if done >= ChildrenPerParent {
		return &models.NextState{Name: StDone}, nil
	}
	return &models.NextState{Name: StWait, NextExecution: time.Now().Add(10 * time.Minute)}, nil
}

type Child struct{ base }

func (w *Child) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *Child) GetAllStates() []models.WorkflowState { return states([]string{StWork}, StDone) }
func (w *Child) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *Child) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	return &models.NextState{Name: StDone, WakeParent: true}, nil
}

// ---- Slow: Work sleeps for sleepMs, used to catch a workflow mid-execution ---

type Slow struct{ base }

func (w *Slow) StateTransitions() map[string][]string {
	return map[string][]string{StInit: {StWork}, StWork: {StDone}}
}
func (w *Slow) GetAllStates() []models.WorkflowState {
	return append(states([]string{StWork}, StDone), models.WorkflowState{Name: StParked, StateType: models.StateManual})
}
func (w *Slow) Init(ctx context.Context) (*models.NextState, error) {
	w.record(StInit)
	return &models.NextState{Name: StWork}, nil
}
func (w *Slow) Work(ctx context.Context) (*models.NextState, error) {
	w.record(StWork)
	ms := w.intVar("sleepMs")
	if ms <= 0 {
		ms = 1500
	}
	time.Sleep(time.Duration(ms) * time.Millisecond)
	return &models.NextState{Name: StDone}, nil
}

// Registry returns the workflow factories, leaving out any type named in omit.
func Registry(env *Env, omit map[string]bool) map[string]func() core.Workflow {
	all := map[string]func() core.Workflow{
		TypeQuick:      func() core.Workflow { return &Quick{base{env: env}} },
		TypeResched:    func() core.Workflow { return &Resched{base{env: env}} },
		TypeFlakyNil:   func() core.Workflow { return &FlakyNil{base{env: env}} },
		TypeFlakyVal:   func() core.Workflow { return &FlakyVal{base{env: env}} },
		TypeAlwaysFail: func() core.Workflow { return &AlwaysFail{base{env: env}} },
		TypePanic:      func() core.Workflow { return &Panic{base{env: env}} },
		TypeParent:     func() core.Workflow { return &Parent{base{env: env}} },
		TypeChild:      func() core.Workflow { return &Child{base{env: env}} },
		TypeSlow:       func() core.Workflow { return &Slow{base{env: env}} },
	}
	for name := range omit {
		delete(all, name)
	}
	return all
}
