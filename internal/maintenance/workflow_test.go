package maintenance

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/internal/engine"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}
func (c *fakeClock) After(d time.Duration) <-chan time.Time { return time.After(0) }
func (c *fakeClock) Sleep(d time.Duration)                  {}

type fakeArchive struct {
	engine.ArchiveRepo
	calls       []string
	archiveRes  []int
	deleteRes   []int
	archiveErr  error
	archiveCut  []time.Time
	deleteCut   []time.Time
	trimMax     []int
	trimRes     int64
	lowestID    int64
	lowestFound bool
	clock       *fakeClock
	step        time.Duration
	alwaysFull  bool
}

// ReleaseAtRestExternalID frees nothing: in these tests no instance at rest holds the id.
func (f *fakeArchive) FindArchivedByExternalID(string) (*domain.Workflow, error) {
	return nil, sql.ErrNoRows
}
func (f *fakeArchive) ReleaseAtRestExternalID(string, string) (int64, error) { return 0, nil }

func next(res *[]int) int {
	if len(*res) == 0 {
		return 0
	}
	v := (*res)[0]
	*res = (*res)[1:]
	return v
}

func (f *fakeArchive) ArchiveBatch(g string, cutoff time.Time, n int) (int, error) {
	f.calls = append(f.calls, "archive")
	f.archiveCut = append(f.archiveCut, cutoff)
	if f.clock != nil {
		f.clock.advance(f.step)
	}
	if f.archiveErr != nil {
		return 0, f.archiveErr
	}
	if f.alwaysFull {
		return 500, nil
	}
	return next(&f.archiveRes), nil
}
func (f *fakeArchive) DeleteArchivedBatch(g string, cutoff time.Time, n int) (int, error) {
	f.calls = append(f.calls, "delete")
	f.deleteCut = append(f.deleteCut, cutoff)
	return next(&f.deleteRes), nil
}
func (f *fakeArchive) TrimActions(g string, max int, wfs int) (int64, error) {
	f.calls = append(f.calls, "trim")
	f.trimMax = append(f.trimMax, max)
	return f.trimRes, nil
}
func (f *fakeArchive) LowestLiveID(t, e string) (int64, bool, error) {
	return f.lowestID, f.lowestFound, nil
}

var t0 = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

func newWF(repo *fakeArchive, clock *fakeClock, vars map[string]string) *Workflow {
	w := NewFactory(repo, clock, "default")().(*Workflow)
	if vars == nil {
		vars = DefaultStateVars()
	}
	w.Setup(&domain.Workflow{ID: 5, ExternalID: ExternalID("default"), ExecutorGroup: "default"})
	w.StateVariables = vars
	return w
}

func TestMaintainLoopsUntilDone(t *testing.T) {
	clock := &fakeClock{now: t0}
	repo := &fakeArchive{archiveRes: []int{500, 500, 120, 0}}
	ns, err := newWF(repo, clock, nil).Maintain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ns.ActionLog, "Archived:1120") {
		t.Errorf("ActionLog = %q", ns.ActionLog)
	}
	if ns.Name != StateMaintain {
		t.Errorf("next state = %s", ns.Name)
	}
	if !ns.NextExecution.Equal(t0.Add(60 * time.Minute)) {
		t.Errorf("NextExecution = %v", ns.NextExecution)
	}
}

func TestMaintainOrderAndCutoffs(t *testing.T) {
	clock := &fakeClock{now: t0}
	repo := &fakeArchive{}
	if _, err := newWF(repo, clock, nil).Maintain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(repo.calls, []string{"delete", "archive", "trim"}) {
		t.Errorf("calls = %v", repo.calls)
	}
	if !repo.deleteCut[0].Equal(t0.AddDate(0, 0, -365)) && !repo.deleteCut[0].Equal(t0.Add(-365*24*time.Hour)) {
		t.Errorf("delete cutoff = %v", repo.deleteCut[0])
	}
	if !repo.archiveCut[0].Equal(t0.Add(-30*24*time.Hour)) && !repo.archiveCut[0].Equal(t0.AddDate(0, 0, -30)) {
		t.Errorf("archive cutoff = %v", repo.archiveCut[0])
	}
	if repo.trimMax[0] != 1000 {
		t.Errorf("trim max = %d", repo.trimMax[0])
	}
}

func TestMaintainSkipsDisabledSteps(t *testing.T) {
	clock := &fakeClock{now: t0}
	repo := &fakeArchive{}
	vars := DefaultStateVars()
	vars[VarArchiveAfterDays] = "0"
	if _, err := newWF(repo, clock, vars).Maintain(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, c := range repo.calls {
		if c == "archive" {
			t.Errorf("ArchiveBatch should not be called: %v", repo.calls)
		}
	}
}

func TestMaintainReportsRepoError(t *testing.T) {
	clock := &fakeClock{now: t0}
	repo := &fakeArchive{archiveErr: errors.New("boom")}
	ns, err := newWF(repo, clock, nil).Maintain(context.Background())
	if err != nil {
		t.Fatalf("error should be nil, got %v", err)
	}
	if !strings.Contains(ns.ActionLog, "Error: boom") {
		t.Errorf("ActionLog = %q", ns.ActionLog)
	}
	if ns.Name != StateMaintain {
		t.Errorf("next state = %s", ns.Name)
	}
}

func TestMaintainTimeBudget(t *testing.T) {
	clock := &fakeClock{now: t0}
	repo := &fakeArchive{alwaysFull: true, clock: clock, step: 30 * time.Second}
	vars := DefaultStateVars()
	vars[VarDeleteArchivedAfterDays] = "0"
	ns, err := newWF(repo, clock, vars).Maintain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.calls) != 2 {
		t.Errorf("expected 2 batches within the budget, got %v", repo.calls)
	}
	if !ns.NextExecution.Equal(clock.Now().Add(time.Minute)) {
		t.Errorf("NextExecution = %v, want now+1m (%v)", ns.NextExecution, clock.Now().Add(time.Minute))
	}
}

func TestMaintainNoActions(t *testing.T) {
	ns, err := newWF(&fakeArchive{}, &fakeClock{now: t0}, nil).Maintain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ns.ActionLog != "No actions" {
		t.Errorf("ActionLog = %q", ns.ActionLog)
	}
}

func TestMaintainActionLogOrder(t *testing.T) {
	repo := &fakeArchive{archiveRes: []int{3, 0}, deleteRes: []int{2, 0}, trimRes: 7}
	vars := DefaultStateVars()
	vars[VarBatchSize] = "bad"
	ns, _ := newWF(repo, &fakeClock{now: t0}, vars).Maintain(context.Background())
	want := `Archived:3 Deleted archived:2 Trimmed actions:7 Problems: batchSize: invalid value "bad"`
	if ns.ActionLog != want {
		t.Errorf("ActionLog = %q, want %q", ns.ActionLog, want)
	}
}

func TestMaintainStopsWhenContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	repo := &fakeArchive{alwaysFull: true}
	ns, err := newWF(repo, &fakeClock{now: t0}, nil).Maintain(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(repo.calls) != 0 {
		t.Errorf("no batches expected, got %v", repo.calls)
	}
	if ns.Name != StateMaintain {
		t.Errorf("next state = %s", ns.Name)
	}
}

func TestMaintainDuplicateFinishes(t *testing.T) {
	repo := &fakeArchive{lowestID: 2, lowestFound: true}
	ns, err := newWF(repo, &fakeClock{now: t0}, nil).Maintain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if ns.Name != StateFinish || ns.ActionLog != "Duplicate of workflow 2, finishing" {
		t.Errorf("got %s / %q", ns.Name, ns.ActionLog)
	}
	if len(repo.calls) != 0 {
		t.Errorf("duplicate must not do work: %v", repo.calls)
	}
}

func TestMaintainDoesNotMutateStateVars(t *testing.T) {
	repo := &fakeArchive{archiveRes: []int{5, 0}}
	vars := DefaultStateVars()
	vars[VarBatchSize] = "bogus"
	before := map[string]string{}
	for k, v := range vars {
		before[k] = v
	}
	w := newWF(repo, &fakeClock{now: t0}, vars)
	if _, err := w.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Maintain(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w.StateVariables, before) {
		t.Errorf("state vars mutated: %v", w.StateVariables)
	}
}

func TestStateMachineShape(t *testing.T) {
	w := newWF(&fakeArchive{}, &fakeClock{now: t0}, nil)
	if w.InitialState() != StateInit {
		t.Errorf("initial = %s", w.InitialState())
	}
	want := map[string][]string{StateInit: {StateMaintain}, StateMaintain: {StateMaintain, StateFinish}}
	if !reflect.DeepEqual(w.StateTransitions(), want) {
		t.Errorf("transitions = %v", w.StateTransitions())
	}
	ns, _ := w.Init(context.Background())
	if ns.Name != StateMaintain {
		t.Errorf("Init -> %s", ns.Name)
	}
}

func TestInitSchedulesFirstRunOneIntervalAhead(t *testing.T) {
	clock := &fakeClock{now: t0}
	w := newWF(&fakeArchive{}, clock, nil)
	ns, err := w.Init(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := t0.Add(60 * time.Minute)
	if ns.Name != StateMaintain || !ns.NextExecution.Equal(want) {
		t.Errorf("Init -> %s at %v, want Maintain at %v", ns.Name, ns.NextExecution, want)
	}
	if wantLog := "First maintenance run scheduled for " + want.Format(time.RFC3339); ns.ActionLog != wantLog {
		t.Errorf("ActionLog = %q, want %q", ns.ActionLog, wantLog)
	}
}

func TestInitUsesConfiguredInterval(t *testing.T) {
	vars := DefaultStateVars()
	vars[VarRunIntervalMinutes] = "15"
	w := newWF(&fakeArchive{}, &fakeClock{now: t0}, vars)
	ns, _ := w.Init(context.Background())
	if want := t0.Add(15 * time.Minute); !ns.NextExecution.Equal(want) {
		t.Errorf("NextExecution = %v, want %v", ns.NextExecution, want)
	}
}

func TestInitFallsBackToDefaultIntervalOnBadValue(t *testing.T) {
	vars := DefaultStateVars()
	vars[VarRunIntervalMinutes] = "bogus"
	w := newWF(&fakeArchive{}, &fakeClock{now: t0}, vars)
	ns, _ := w.Init(context.Background())
	if want := t0.Add(60 * time.Minute); !ns.NextExecution.Equal(want) {
		t.Errorf("NextExecution = %v, want %v", ns.NextExecution, want)
	}
}

// ---- EnsureInstance ----

type fakeWorkflows struct {
	engine.WorkflowRepo
	saved []*domain.Workflow
}

func (f *fakeWorkflows) Save(wf *domain.Workflow) (int64, error) {
	f.saved = append(f.saved, wf)
	return int64(len(f.saved)), nil
}

func TestEnsureInstance(t *testing.T) {
	t.Setenv(config.MAINTENANCE_ENABLED, "")
	t.Setenv(config.ENGINE_EXECUTOR_GROUP, "g1")
	clock := &fakeClock{now: t0}
	wfs := &fakeWorkflows{}
	archive := &fakeArchive{}

	if err := EnsureInstance(wfs, archive, clock, "g1"); err != nil {
		t.Fatal(err)
	}
	if len(wfs.saved) != 1 {
		t.Fatalf("saved %d", len(wfs.saved))
	}
	wf := wfs.saved[0]
	if wf.WorkflowType != WorkflowType || wf.ExternalID != "gopherflowMaintenance:g1" || wf.Status != "NEW" ||
		wf.ExecutorGroup != "g1" || !wf.NextActivation.Valid || !wf.NextActivation.Time.Equal(t0) {
		t.Errorf("unexpected instance %+v", wf)
	}
	if wf.State != StateInit {
		t.Errorf("state = %q", wf.State)
	}
	if !strings.Contains(wf.StateVars.String, `"archiveAfterDays":"30"`) {
		t.Errorf("state vars = %s", wf.StateVars.String)
	}

	// an existing live instance means nothing is inserted
	archive.lowestFound, archive.lowestID = true, 1
	if err := EnsureInstance(wfs, archive, clock, "g1"); err != nil {
		t.Fatal(err)
	}
	if len(wfs.saved) != 1 {
		t.Errorf("second call inserted: %d", len(wfs.saved))
	}
}

func TestEnsureInstanceDisabled(t *testing.T) {
	t.Setenv(config.MAINTENANCE_ENABLED, "false")
	wfs := &fakeWorkflows{}
	if err := EnsureInstance(wfs, &fakeArchive{}, &fakeClock{now: t0}, "default"); err != nil {
		t.Fatal(err)
	}
	if len(wfs.saved) != 0 {
		t.Errorf("disabled setting inserted %d", len(wfs.saved))
	}
}

func TestMaintainHugeDaysNeverCallsRepo(t *testing.T) {
	repo := &fakeArchive{}
	vars := DefaultStateVars()
	vars[VarArchiveAfterDays] = "9223372036854775807"
	ns, err := newWF(repo, &fakeClock{now: t0}, vars).Maintain(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range repo.calls {
		if c == "archive" {
			t.Errorf("ArchiveBatch called: %v", repo.calls)
		}
	}
	if !strings.Contains(ns.ActionLog, "Problems:") {
		t.Errorf("ActionLog = %q", ns.ActionLog)
	}
}

func TestMaintainNextExecutionAlwaysInFuture(t *testing.T) {
	vars := DefaultStateVars()
	vars[VarRunIntervalMinutes] = "9223372036854775807"
	ns, _ := newWF(&fakeArchive{}, &fakeClock{now: t0}, vars).Maintain(context.Background())
	if !ns.NextExecution.Equal(t0.Add(60 * time.Minute)) {
		t.Errorf("NextExecution = %v", ns.NextExecution)
	}
}

func TestMaintainBudgetExpiredBeforeTrimReschedulesSoon(t *testing.T) {
	clock := &fakeClock{now: t0}
	repo := &fakeArchive{clock: clock, step: 61 * time.Second}
	vars := DefaultStateVars()
	vars[VarDeleteArchivedAfterDays] = "0"
	ns, _ := newWF(repo, clock, vars).Maintain(context.Background())
	for _, c := range repo.calls {
		if c == "trim" {
			t.Errorf("trim should be skipped: %v", repo.calls)
		}
	}
	if !ns.NextExecution.Equal(clock.Now().Add(time.Minute)) {
		t.Errorf("NextExecution = %v", ns.NextExecution)
	}
}

type lookupErrArchive struct{ fakeArchive }

func (f *lookupErrArchive) LowestLiveID(t, e string) (int64, bool, error) {
	return 0, false, errors.New("lookup failed")
}

func TestMaintainReportsLowestLiveIDError(t *testing.T) {
	repo := &lookupErrArchive{}
	w := NewFactory(repo, &fakeClock{now: t0}, "default")().(*Workflow)
	w.Setup(&domain.Workflow{ID: 5, ExternalID: ExternalID("default")})
	w.StateVariables = DefaultStateVars()
	ns, err := w.Maintain(context.Background())
	if err != nil || ns.Name != StateMaintain || !strings.Contains(ns.ActionLog, "Error: lookup failed") {
		t.Errorf("%v %+v", err, ns)
	}
	if len(repo.calls) == 0 {
		t.Error("run should continue after a lookup error")
	}
}

type dupWorkflows struct{ engine.WorkflowRepo }

func (dupWorkflows) Save(*domain.Workflow) (int64, error) {
	return 0, errors.New("constraint failed: UNIQUE constraint failed: workflow.external_id (2067)")
}

// Two nodes starting together both see no instance; the one whose insert hits the unique index is fine.
func TestEnsureInstanceLosingTheRaceIsNotAnError(t *testing.T) {
	t.Setenv(config.MAINTENANCE_ENABLED, "")
	if err := EnsureInstance(dupWorkflows{}, &fakeArchive{}, &fakeClock{now: t0}, "g1"); err != nil {
		t.Errorf("EnsureInstance = %v, want nil", err)
	}
}

// finishedHolder simulates a finished maintenance instance holding the external id: the first insert hits the
// unique index, ReleaseAtRestExternalID frees the id, and the second insert succeeds.
type finishedHolder struct {
	engine.WorkflowRepo
	held  bool
	saved int
}

func (f *finishedHolder) Save(*domain.Workflow) (int64, error) {
	if f.held {
		return 0, errors.New("constraint failed: UNIQUE constraint failed: workflow.external_id (2067)")
	}
	f.saved++
	return 9, nil
}

type releasingArchive struct {
	fakeArchive
	holder   *finishedHolder
	released []string
}

func (a *releasingArchive) ReleaseAtRestExternalID(workflowType, externalID string) (int64, error) {
	a.released = append(a.released, workflowType+"|"+externalID)
	if a.holder.held {
		a.holder.held = false
		return 1, nil
	}
	return 0, nil
}

func TestEnsureInstanceReplacesFinishedInstance(t *testing.T) {
	t.Setenv(config.MAINTENANCE_ENABLED, "")
	holder := &finishedHolder{held: true}
	archive := &releasingArchive{holder: holder}

	if err := EnsureInstance(holder, archive, &fakeClock{now: t0}, "g1"); err != nil {
		t.Fatalf("EnsureInstance: %v", err)
	}
	if holder.saved != 1 {
		t.Errorf("new instances saved = %d, want 1", holder.saved)
	}
	if len(archive.released) != 1 || archive.released[0] != WorkflowType+"|gopherflowMaintenance:g1" {
		t.Errorf("released = %v", archive.released)
	}
}
