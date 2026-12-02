package web

import (
	"database/sql"
	"strconv"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

var vmNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func vmExec(id int64, ago time.Duration) *domain.Executor {
	return &domain.Executor{ID: id, Name: "n" + strconv.FormatInt(id, 10), Started: vmNow.Add(-5 * time.Hour), LastActive: vmNow.Add(-ago)}
}

func TestBuildVMSplitsLiveAndStopped(t *testing.T) {
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{
		vmExec(1, 30*time.Second), vmExec(2, 90*time.Second), vmExec(3, 3*time.Minute), vmExec(4, 5*time.Hour),
	}})
	if vm.LiveCount != 2 || vm.RegisteredCount != 4 || len(vm.Stopped) != 2 {
		t.Fatalf("got live=%d reg=%d stopped=%d", vm.LiveCount, vm.RegisteredCount, len(vm.Stopped))
	}
	if vm.Nodes[0].ID <= vm.Nodes[1].ID {
		t.Fatalf("nodes not descending: %d %d", vm.Nodes[0].ID, vm.Nodes[1].ID)
	}
}

func TestBuildVMTotals(t *testing.T) {
	a, b := vmExec(1, time.Second), vmExec(2, time.Second)
	a.WorkerCount, a.BusyWorkers = 15, 9
	b.WorkerCount, b.BusyWorkers = 15, 14
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{a, b}})
	if vm.BusyTotal != 23 || vm.WorkerTotal != 30 || vm.BusyPct != 77 {
		t.Fatalf("got %d/%d %d%%", vm.BusyTotal, vm.WorkerTotal, vm.BusyPct)
	}
	// Nodes are id descending: b first.
	if !vm.Nodes[0].Hot || vm.Nodes[1].Hot {
		t.Fatalf("hot flags wrong: %v %v", vm.Nodes[0].Hot, vm.Nodes[1].Hot)
	}
}

func TestBuildVMClampsOverCapacity(t *testing.T) {
	e := vmExec(1, time.Second)
	e.BusyWorkers, e.WorkerCount, e.QueueDepth, e.QueueCapacity = 20, 15, 31, 15
	n := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{e}}).Nodes[0]
	if n.Busy != 20 || len(n.Slots) != 15 || n.QueuePct != 100 {
		t.Fatalf("busy=%d slots=%d pct=%d", n.Busy, len(n.Slots), n.QueuePct)
	}
	for i, s := range n.Slots {
		if !s {
			t.Fatalf("slot %d not busy", i)
		}
	}
}

func TestBuildVMLegacyExecutor(t *testing.T) {
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{vmExec(1, time.Second)}})
	n := vm.Nodes[0]
	if n.KnownCapacity || n.Group != "–" || n.Version != "–" || len(n.Slots) != 0 || n.Hot {
		t.Fatalf("legacy node wrong: %+v", n)
	}
	if vm.BusyPct != 0 {
		t.Fatalf("BusyPct = %d", vm.BusyPct)
	}
}

func TestBuildVMStats(t *testing.T) {
	live, stopped := vmExec(1, time.Second), vmExec(2, 5*time.Hour)
	in := executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{live, stopped}, Stats: []domain.ExecutorStat{
		{ExecutorID: 1, Bucket: vmNow.Add(-2 * time.Minute), RunsFinished: 10},
		{ExecutorID: 1, Bucket: vmNow.Add(-20 * time.Minute), RunsFinished: 5, Errors: 2},
		{ExecutorID: 2, Bucket: vmNow.Add(-4 * time.Minute), RunsFinished: 20, Retries: 1, Repairs: 1},
	}}
	vm := buildExecutorsLiveVM(in)
	if vm.RunsPerMin != 6 || vm.Errors15 != 0 || vm.Retries15 != 1 || vm.Repairs15 != 1 {
		t.Fatalf("cluster: %+v", vm)
	}
	n := vm.Nodes[0]
	if n.RunsPerMin != 2 || n.ErrorsHour != 2 {
		t.Fatalf("node: rpm=%d errs=%d", n.RunsPerMin, n.ErrorsHour)
	}
	if vm.ClusterChart == "" || n.Spark == "" || vm.ThroughputSpark == "" {
		t.Fatal("charts empty")
	}
}

func TestBuildVMStatsIgnoresOutOfWindow(t *testing.T) {
	in := executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{vmExec(1, time.Second)}, Stats: []domain.ExecutorStat{
		{ExecutorID: 1, Bucket: vmNow.Add(-3 * time.Hour), RunsFinished: 1},
		{ExecutorID: 1, Bucket: vmNow.Add(10 * time.Minute), RunsFinished: 1},
	}}
	buildExecutorsLiveVM(in) // must not panic
}

func TestBuildVMRunning(t *testing.T) {
	e := vmExec(1, time.Second)
	var wfs []domain.Workflow
	for i := 0; i < 7; i++ {
		wfs = append(wfs, domain.Workflow{
			ID: int64(100 + i), WorkflowType: "wf", State: "S",
			ExecutorID: sql.NullString{String: "1", Valid: true},
			Modified:   vmNow.Add(-time.Duration(41+i) * time.Second),
		})
	}
	// first in input is the newest; the oldest must come first in output.
	n := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{e}, Executing: wfs}).Nodes[0]
	if len(n.Running) != 5 || n.MoreRunning != 2 {
		t.Fatalf("running=%d more=%d", len(n.Running), n.MoreRunning)
	}
	if n.Running[0].ID != 106 || n.Running[0].InStep != "47s" {
		t.Fatalf("first = %+v", n.Running[0])
	}
	if n.Running[4].InStep != "43s" {
		t.Fatalf("last = %+v", n.Running[4])
	}
}

func TestBuildVMEmpty(t *testing.T) {
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow})
	if vm.LiveCount != 0 || len(vm.Nodes) != 0 || len(vm.Stopped) != 0 || vm.OverdueOldest != "" {
		t.Fatalf("%+v", vm)
	}
}

func TestBuildVMOverdue(t *testing.T) {
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, OverdueCount: 3,
		OverdueOldest: sql.NullTime{Time: vmNow.Add(-9 * time.Second), Valid: true}})
	if vm.OverdueCount != 3 || vm.OverdueOldest != "9s" {
		t.Fatalf("%d %q", vm.OverdueCount, vm.OverdueOldest)
	}
}

func TestBuildVMStoppedRow(t *testing.T) {
	e := &domain.Executor{ID: 7, Name: "old", Started: vmNow.Add(-5 * time.Hour), LastActive: vmNow.Add(-4 * time.Hour)}
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{e}, RunTotals: map[int64]int64{7: 1620}})
	r := vm.Stopped[0]
	if r.RanFor != "1h 0m" || r.Runs != 1620 || r.LastAlive != "4h ago" || r.Group != "–" {
		t.Fatalf("%+v", r)
	}
	if want := e.Started.Local().Format("2006-01-02 15:04:05"); r.Started != want {
		t.Fatalf("started %q want %q", r.Started, want)
	}
}

func TestFormatDuration(t *testing.T) {
	cases := map[time.Duration]string{
		9 * time.Second: "9s", 21 * time.Minute: "21m", 81 * time.Minute: "1h 21m",
		51 * time.Hour: "2d 3h", -time.Second: "0s", 60 * time.Minute: "1h 0m",
	}
	for d, want := range cases {
		if got := formatDuration(d); got != want {
			t.Errorf("%v: got %q want %q", d, got, want)
		}
	}
}
