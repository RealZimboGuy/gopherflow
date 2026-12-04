package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

// signalWF keeps real state variables and records what Step1 saw.
type signalWF struct {
	MockWorkflow
	vars    map[string]string
	visited []string
	seen    map[string]string
}

func (s *signalWF) GetStateVariables() map[string]string { return s.vars }
func (s *signalWF) Start(ctx context.Context) (models.NextState, error) {
	s.visited = append(s.visited, "Start")
	return models.NextState{Name: "Step1"}, nil
}
func (s *signalWF) Step1(ctx context.Context) (models.NextState, error) {
	s.visited = append(s.visited, "Step1")
	s.seen = map[string]string{}
	for k, v := range s.vars {
		s.seen[k] = v
	}
	return models.NextState{Name: string(models.StateEnd)}, nil
}

func sig(id int64, name, state string, payload map[string]string) domain.WorkflowSignal {
	b, _ := json.Marshal(payload)
	return domain.WorkflowSignal{ID: id, WorkflowID: 1, Name: name, Payload: string(b), TargetState: state}
}

type consumeCall struct {
	vars  string
	state string
	ids   []int64
}

func runWithSignals(t *testing.T, wf *signalWF, signals []domain.WorkflowSignal) (*consumeCall, []domain.WorkflowAction) {
	t.Helper()
	var consumed *consumeCall
	var actions []domain.WorkflowAction
	repo := &MockWorkflowRepo{
		PendingSignalsFunc: func(id int64) ([]domain.WorkflowSignal, error) { return signals, nil },
		ConsumeSignalsFunc: func(id int64, vars, state string, ids []int64) error {
			consumed = &consumeCall{vars, state, ids}
			return nil
		},
	}
	actRepo := &MockWorkflowActionRepo{SaveFunc: func(a *domain.WorkflowAction) (int64, error) {
		actions = append(actions, *a)
		return 1, nil
	}}
	RunWorkflow(context.Background(), wf, repo, actRepo, 1, "w", nil)
	return consumed, actions
}

func newSignalWF(vars map[string]string) *signalWF {
	return &signalWF{MockWorkflow: MockWorkflow{WorkflowData: domain.Workflow{ID: 1, State: string(models.StateStart)}}, vars: vars}
}

func TestSignalMergesPayload(t *testing.T) {
	wf := newSignalWF(map[string]string{"keep": "1", "approved": "no"})
	consumed, actions := runWithSignals(t, wf, []domain.WorkflowSignal{sig(7, "approve", "", map[string]string{"approved": "yes"})})

	if wf.seen["approved"] != "yes" || wf.seen["keep"] != "1" || wf.seen["lastSignal"] != "approve" {
		t.Errorf("vars seen in Step1 = %v, want approved=yes keep=1 lastSignal=approve", wf.seen)
	}
	if consumed == nil || len(consumed.ids) != 1 || consumed.ids[0] != 7 {
		t.Fatalf("consumed = %+v, want ids [7]", consumed)
	}
	var stored map[string]string
	_ = json.Unmarshal([]byte(consumed.vars), &stored)
	if stored["approved"] != "yes" {
		t.Errorf("stored vars = %s, want approved=yes", consumed.vars)
	}
	n := 0
	for _, a := range actions {
		if a.Type == "SIGNAL" && a.Name == "approve" {
			n++
		}
	}
	if n != 1 {
		t.Errorf("SIGNAL actions = %d, want 1", n)
	}
}

func TestSignalOrderLaterWins(t *testing.T) {
	wf := newSignalWF(map[string]string{})
	consumed, _ := runWithSignals(t, wf, []domain.WorkflowSignal{
		sig(3, "first", "", map[string]string{"k": "a", "only1": "x"}),
		sig(4, "second", "", map[string]string{"k": "b"}),
	})
	if wf.seen["k"] != "b" || wf.seen["only1"] != "x" || wf.seen["lastSignal"] != "second" {
		t.Errorf("vars = %v, want k=b only1=x lastSignal=second", wf.seen)
	}
	if consumed == nil || len(consumed.ids) != 2 {
		t.Errorf("consumed = %+v, want two ids", consumed)
	}
}

func TestSignalAppliesTargetState(t *testing.T) {
	wf := newSignalWF(map[string]string{})
	consumed, _ := runWithSignals(t, wf, []domain.WorkflowSignal{
		sig(5, "jump", "Step1", nil),
		sig(6, "data", "", map[string]string{"x": "1"}), // a later signal without a state keeps the jump
	})
	if len(wf.visited) == 0 || wf.visited[0] != "Step1" {
		t.Errorf("visited = %v, want to start at Step1", wf.visited)
	}
	if consumed == nil || consumed.state != "Step1" {
		t.Errorf("consumed = %+v, want state Step1 stored", consumed)
	}
}

func TestNoSignalsWritesNothing(t *testing.T) {
	wf := newSignalWF(map[string]string{})
	consumed, _ := runWithSignals(t, wf, nil)
	if consumed != nil {
		t.Errorf("ConsumeSignals called with no signals: %+v", consumed)
	}
}

// After a run that did not finish the workflow, a signal that arrived during the run makes it due now.
func TestRunEndWakesForPendingSignal(t *testing.T) {
	var woke []int64
	repo := &MockWorkflowRepo{WakeIfSignalledFunc: func(id int64) error { woke = append(woke, id); return nil }}
	p := &waitingParent{MockWorkflow{WorkflowData: domain.Workflow{ID: 7, State: "Step1"}}}
	RunWorkflow(context.Background(), p, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(woke) != 1 || woke[0] != 7 {
		t.Errorf("WakeIfSignalled calls = %v, want [7]", woke)
	}
}

// A run that finishes the workflow still checks for signals that arrived during it, so the workflow reopens.
func TestCompletedRunChecksForSignals(t *testing.T) {
	var woke []int64
	repo := &MockWorkflowRepo{WakeIfSignalledFunc: func(id int64) error { woke = append(woke, id); return nil }}
	RunWorkflow(context.Background(), &MockWorkflow{WorkflowData: domain.Workflow{ID: 5, State: "Step1"}}, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(woke) != 1 || woke[0] != 5 {
		t.Errorf("WakeIfSignalled calls = %v, want [5]", woke)
	}
}

// A workflow that fails for good is released (no executor) and checked for signals, so a signal can reopen it.
func TestFailedRunReleasesAndChecksForSignals(t *testing.T) {
	var cleared, woke []int64
	repo := &MockWorkflowRepo{
		ClearExecutorIdFunc: func(id int64) error { cleared = append(cleared, id); return nil },
		WakeIfSignalledFunc: func(id int64) error { woke = append(woke, id); return nil },
	}
	wf := &MockWorkflow{ShouldError: true, WorkflowData: domain.Workflow{ID: 6, State: "Step1", RetryCount: 10}}
	RunWorkflow(context.Background(), wf, repo, &MockWorkflowActionRepo{}, 1, "w", nil)
	if len(cleared) != 1 || len(woke) != 1 || woke[0] != 6 {
		t.Errorf("ClearExecutorId calls = %v, WakeIfSignalled calls = %v; want one each for 6", cleared, woke)
	}
}

// The history records the payload's keys, sorted, never its values.
func TestSignalHistoryRecordsKeysOnly(t *testing.T) {
	wf := newSignalWF(map[string]string{})
	_, actions := runWithSignals(t, wf, []domain.WorkflowSignal{
		sig(7, "message 0420", "Step1", map[string]string{"msg": "30343230B2380000", "amount": "500"}),
		sig(8, "ping", "", nil),
	})
	got := map[string]string{}
	for _, a := range actions {
		if a.Type == "SIGNAL" {
			got[a.Name] = a.Text
		}
	}
	if want := "Signal received, moving to Step1: keys amount, msg"; got["message 0420"] != want {
		t.Errorf("SIGNAL text = %q, want %q", got["message 0420"], want)
	}
	if want := "Signal received"; got["ping"] != want {
		t.Errorf("SIGNAL text without payload = %q, want %q", got["ping"], want)
	}
	if wf.seen["msg"] != "30343230B2380000" {
		t.Errorf("payload value did not reach the state variables: %v", wf.seen)
	}
}
