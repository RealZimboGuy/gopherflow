package web

import (
	"database/sql"
	"strconv"
	"strings"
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
		if s != slotBusy {
			t.Fatalf("slot %d = %q, want busy", i, s)
		}
	}
}

func TestBuildVMPeakBusyFromStats(t *testing.T) {
	e := vmExec(1, time.Second)
	e.WorkerCount, e.BusyWorkers = 6, 0
	in := executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{e}, Stats: []domain.ExecutorStat{
		{ExecutorID: 1, Bucket: vmNow.Add(-30 * time.Second), BusyWorkers: 6, RunsFinished: 150},
		{ExecutorID: 1, Bucket: vmNow.Add(-90 * time.Second), BusyWorkers: 4},
		{ExecutorID: 1, Bucket: vmNow.Add(-5 * time.Minute), BusyWorkers: 9}, // older than 2 min: ignored
	}}
	vm := buildExecutorsLiveVM(in)
	n := vm.Nodes[0]
	if n.Busy != 0 || n.PeakBusy != 6 || n.Hot {
		t.Fatalf("busy=%d peak=%d hot=%v, want 0, 6, false", n.Busy, n.PeakBusy, n.Hot)
	}
	if vm.PeakTotal != 6 || vm.BusyTotal != 0 {
		t.Fatalf("PeakTotal=%d BusyTotal=%d, want 6 and 0", vm.PeakTotal, vm.BusyTotal)
	}
	for i, s := range n.Slots {
		if s != slotPeak {
			t.Fatalf("slot %d = %q, want peak", i, s)
		}
	}
}

func TestBuildVMPeakBusySlots(t *testing.T) {
	e := vmExec(1, time.Second)
	e.WorkerCount, e.BusyWorkers = 6, 2
	in := executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{e}, Stats: []domain.ExecutorStat{
		{ExecutorID: 1, Bucket: vmNow.Add(-30 * time.Second), BusyWorkers: 4},
		{ExecutorID: 2, Bucket: vmNow.Add(-30 * time.Second), BusyWorkers: 6}, // another node
	}}
	n := buildExecutorsLiveVM(in).Nodes[0]
	want := []string{slotBusy, slotBusy, slotPeak, slotPeak, slotIdle, slotIdle}
	if n.PeakBusy != 4 || len(n.Slots) != len(want) {
		t.Fatalf("peak=%d slots=%v", n.PeakBusy, n.Slots)
	}
	for i := range want {
		if n.Slots[i] != want[i] {
			t.Fatalf("slots = %v, want %v", n.Slots, want)
		}
	}
}

func TestBuildVMPeakBusyFallsBackToHeartbeat(t *testing.T) {
	a, b := vmExec(1, time.Second), vmExec(2, time.Second)
	a.WorkerCount, a.BusyWorkers = 6, 3 // no stats rows (old binary)
	b.WorkerCount, b.BusyWorkers = 6, 5 // stats peak lower than the heartbeat
	in := executorsLiveInput{Now: vmNow, Executors: []*domain.Executor{a, b}, Stats: []domain.ExecutorStat{
		{ExecutorID: 2, Bucket: vmNow.Add(-30 * time.Second), BusyWorkers: 1},
	}}
	vm := buildExecutorsLiveVM(in)
	for _, n := range vm.Nodes {
		if n.PeakBusy != n.Busy {
			t.Errorf("node %d: peak=%d busy=%d, want equal", n.ID, n.PeakBusy, n.Busy)
		}
	}
	if vm.PeakTotal != 8 {
		t.Errorf("PeakTotal = %d, want 8", vm.PeakTotal)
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
		{ExecutorID: 1, Bucket: vmNow.Add(-3 * time.Hour), RunsFinished: 100, Errors: 100},
		{ExecutorID: 1, Bucket: vmNow.Add(10 * time.Minute), RunsFinished: 100, Errors: 100, BusyWorkers: 9},
	}}
	vm := buildExecutorsLiveVM(in) // must not panic
	if vm.RunsPerMin != 0 || vm.Errors15 != 0 || vm.Nodes[0].PeakBusy != 0 {
		t.Fatalf("out-of-window rows counted: rpm=%d errs15=%d peak=%d", vm.RunsPerMin, vm.Errors15, vm.Nodes[0].PeakBusy)
	}
}

func TestBuildVMChartEndsAtLastCompleteMinute(t *testing.T) {
	now := vmNow.Add(30 * time.Second) // half way through the 12:00 minute
	e := vmExec(1, time.Second)
	e.LastActive = now.Add(-time.Second)
	in := executorsLiveInput{Now: now, Executors: []*domain.Executor{e}, Stats: []domain.ExecutorStat{
		{ExecutorID: 1, Bucket: now.Add(-10 * time.Second), RunsFinished: 50, Errors: 3},  // current minute
		{ExecutorID: 1, Bucket: vmNow.Add(-20 * time.Second), RunsFinished: 7, Errors: 0}, // previous minute
	}}
	vm := buildExecutorsLiveVM(in)
	if vm.RunsPerMin != 11 { // (50 + 7) / 5
		t.Errorf("RunsPerMin = %d, want 11 (current-minute row counts)", vm.RunsPerMin)
	}
	if vm.Errors15 != 3 {
		t.Errorf("Errors15 = %d, want 3", vm.Errors15)
	}
	chart := string(vm.ClusterChart)
	if strings.Contains(chart, "50 runs") {
		t.Errorf("current-minute row must not be in the chart: %s", chart)
	}
	if strings.Count(chart, `fill="#06b6d4"`) != 1 || !strings.Contains(chart, "7 runs, 0 errors") {
		t.Errorf("chart should hold only the previous minute's row: %s", chart)
	}
	// The previous minute's row is the last (rightmost) of 60 bars: x = 59*10 + 1.
	if !strings.Contains(chart, `x="591.0"`) {
		t.Errorf("previous minute is not the last slot: %s", chart)
	}
	// Each of the 60 minutes has a hover target naming its minute; the last is 11:59.
	if n := strings.Count(chart, "data-tip="); n != 60 {
		t.Errorf("want 60 hover targets, got %d", n)
	}
	if want := vmNow.Add(-time.Minute).Local().Format("15:04") + " · 7 runs, 0 errors"; !strings.Contains(chart, want) {
		t.Errorf("missing tip %q: %s", want, chart)
	}
}

func TestStatsWindowCoversSlotZeroLateInMinute(t *testing.T) {
	now := vmNow.Add(59*time.Second + 900*time.Millisecond) // 12:00:59.9
	slotZero := vmNow.Add(-time.Hour)                       // 11:00:00, start of the leftmost bar
	if got := statsWindowStart(now); got.After(slotZero) {
		t.Fatalf("stats window starts at %v, after slot 0 (%v): its rows would not be loaded", got, slotZero)
	}
	e := vmExec(1, time.Second)
	e.LastActive = now.Add(-time.Second)
	in := executorsLiveInput{Now: now, Executors: []*domain.Executor{e}, Stats: []domain.ExecutorStat{
		{ExecutorID: 1, Bucket: slotZero, RunsFinished: 4, Errors: 2},
	}}
	vm := buildExecutorsLiveVM(in)
	if n := vm.Nodes[0]; n.ErrorsHour != 2 {
		t.Errorf("ErrorsHour = %d, want 2 (slot 0 row counted)", n.ErrorsHour)
	}
	if chart := string(vm.ClusterChart); !strings.Contains(chart, `<rect x="1.0"`) || !strings.Contains(chart, "4 runs, 2 errors") {
		t.Errorf("slot 0 row is not the leftmost bar: %s", chart)
	}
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
	if vm.LiveCount != 0 || len(vm.Nodes) != 0 || len(vm.Stopped) != 0 || vm.OverdueOldest != "" ||
		vm.PeakTotal != 0 || vm.OverdueText != "0" {
		t.Fatalf("%+v", vm)
	}
}

func TestBuildVMOverdueCapped(t *testing.T) {
	if got := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, OverdueCount: 10001}).OverdueText; got != "10000+" {
		t.Errorf("10001 overdue: OverdueText = %q, want 10000+", got)
	}
	if got := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, OverdueCount: 10000}).OverdueText; got != "10000" {
		t.Errorf("10000 overdue: OverdueText = %q, want 10000", got)
	}
}

func TestNewestIDs(t *testing.T) {
	ids := []int64{3, 9, 1, 7, 5}
	got := newestIDs(ids, 3)
	if len(got) != 3 || got[0] != 9 || got[1] != 7 || got[2] != 5 {
		t.Fatalf("newestIDs = %v, want [9 7 5]", got)
	}
	if ids[0] != 3 {
		t.Fatalf("input was modified: %v", ids)
	}
	if got := newestIDs(ids, 50); len(got) != 5 {
		t.Fatalf("short input: %v", got)
	}
}

func TestBuildVMOverdue(t *testing.T) {
	vm := buildExecutorsLiveVM(executorsLiveInput{Now: vmNow, OverdueCount: 3,
		OverdueOldest: sql.NullTime{Time: vmNow.Add(-9 * time.Second), Valid: true}})
	if vm.OverdueCount != 3 || vm.OverdueText != "3" || vm.OverdueOldest != "9s" {
		t.Fatalf("%d %q %q", vm.OverdueCount, vm.OverdueText, vm.OverdueOldest)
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
