package web

import (
	"fmt"
	"html/template"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

var tlStart = time.Date(2026, 12, 3, 8, 39, 21, 0, time.UTC)

// tlLog builds an action log from "offset type name text" rows, in the order
// the executor wrote them. Executor 7 wrote every row unless the type is
// prefixed with "user:", which marks a row written through the API.
func tlLog(rows ...[4]string) []domain.WorkflowAction {
	out := make([]domain.WorkflowAction, 0, len(rows))
	for i, r := range rows {
		d, err := time.ParseDuration(r[0])
		if err != nil {
			panic(err)
		}
		a := domain.WorkflowAction{ID: int64(i + 1), ExecutorID: 7, Type: r[1], Name: r[2], Text: r[3], DateTime: tlStart.Add(d)}
		if strings.HasPrefix(a.Type, "user:") {
			a.Type, a.ExecutorID = strings.TrimPrefix(a.Type, "user:"), 0
		}
		out = append(out, a)
	}
	return out
}

func tlAt(d time.Duration) time.Time { return tlStart.Add(d) }

func TestTimelineOfARunWithAScheduledWait(t *testing.T) {
	actions := tlLog(
		[4]string{"0ms", "SCHEDULED", "SCHEDULED", "Scheduled for Execution"},
		[4]string{"2ms", "EXECUTING", "EXECUTING", "EXECUTING"},
		[4]string{"3ms", "STARTING", "EXECUTING", "Starting Workflow"},
		[4]string{"15ms", "TRANSITION", "Validate", "From Validate to Post"},
		[4]string{"16ms", "LOG", "Post", "Validate: voucher ok"},
		[4]string{"95ms", "TRANSITION", "Post", "From Post to AwaitWindow"},
		[4]string{"96ms", "SCHEDULE_ACTIVATION", "AwaitWindow", "2026-12-03 08:42:21 +0000 UTC m=+192.01"},
		[4]string{"97ms", "FINISHED", "AwaitWindow", "FINISHED"},
		[4]string{"3m0s", "SCHEDULED", "SCHEDULED", "Scheduled for Execution"},
		[4]string{"3m0.004s", "EXECUTING", "EXECUTING", "EXECUTING"},
		[4]string{"3m0.010s", "TRANSITION", "AwaitWindow", "From AwaitWindow to Completed"},
		[4]string{"3m0.011s", "LOG", "Completed", "AwaitWindow: window passed"},
		[4]string{"3m0.012s", "END", "Completed", "workflow complete"},
		[4]string{"3m0.013s", "FINISHED", "Completed", "FINISHED"},
	)
	// The repository returns the newest first; the order given must not matter.
	reversed := make([]domain.WorkflowAction, len(actions))
	for i, a := range actions {
		reversed[len(actions)-1-i] = a
	}
	v := buildTimelineVisits(reversed, tlAt(time.Hour), true)

	if len(v) != 4 {
		t.Fatalf("want 4 visits, got %d: %+v", len(v), v)
	}
	validate, post, await, done := v[0], v[1], v[2], v[3]
	if validate.State != "Validate" || validate.waited() != 2*time.Millisecond || validate.executed() != 13*time.Millisecond {
		t.Errorf("Validate: %+v", validate)
	}
	if len(validate.Notes) != 1 || validate.Notes[0] != "Validate: voucher ok" {
		t.Errorf("a state's log line belongs to the state that wrote it: %+v", validate.Notes)
	}
	if post.State != "Post" || post.waited() != 0 || post.executed() != 80*time.Millisecond {
		t.Errorf("Post: %+v", post)
	}
	// AwaitWindow was entered at 95ms, picked up at 3m0.004s and ran for 6ms.
	if await.State != "AwaitWindow" || await.waited() != 3*time.Minute+4*time.Millisecond-95*time.Millisecond || await.executed() != 6*time.Millisecond {
		t.Errorf("AwaitWindow: waited %v executed %v", await.waited(), await.executed())
	}
	if await.WaitReason != "next activation 2026-12-03 08:42:21 +0000 UTC" {
		t.Errorf("wait reason = %q", await.WaitReason)
	}
	if done.State != "Completed" || !done.Terminal || !done.ExecStart.IsZero() || done.End != done.Enter {
		t.Errorf("the end state is reached, not run: %+v", done)
	}

	vm := buildTimeline(v)
	if len(vm.Rows) != 4 || len(vm.Breaks) != 1 || vm.Breaks[0].Label != "2m 59s" {
		t.Fatalf("want 4 rows and one shortened wait of 2m 59s: %+v", vm.Breaks)
	}
	if vm.Total != "3m 0s" || vm.Executing != "99ms" {
		t.Errorf("summary total %q executing %q", vm.Total, vm.Executing)
	}
	if !vm.Rows[3].Marker || vm.Rows[3].HasExec || vm.Rows[2].Marker {
		t.Errorf("only the end state is a marker: %+v", vm.Rows)
	}
	// The three-minute wait must not squash the 80ms step to nothing: with the
	// wait shortened, Post is still a sizeable share of the width.
	if w := cssWidth(t, vm.Rows[1].Exec); w < 20 {
		t.Errorf("Post is %.2f%% wide; the long wait was not shortened", w)
	}
	if !strings.Contains(vm.Rows[2].Tip, "waited 2m 59s (next activation") || !strings.Contains(vm.Rows[0].Tip, "· Validate: voucher ok") {
		t.Errorf("tips: %q / %q", vm.Rows[2].Tip, vm.Rows[0].Tip)
	}
}

func TestTimelineOfRetriesThatFail(t *testing.T) {
	v := buildTimelineVisits(tlLog(
		[4]string{"0ms", "SCHEDULED", "SCHEDULED", ""},
		[4]string{"1ms", "EXECUTING", "EXECUTING", ""},
		[4]string{"10ms", "TRANSITION", "Validate", "From Validate to Post"},
		[4]string{"510ms", "ERROR", "Post", "timeout"},
		[4]string{"511ms", "RETRY", "Post", "Retry at  :..."},
		[4]string{"30.5s", "SCHEDULED", "SCHEDULED", ""},
		[4]string{"30.51s", "EXECUTING", "EXECUTING", ""},
		[4]string{"31.01s", "ERROR", "Post", "timeout again"},
		[4]string{"31.011s", "FAILED", "Post", "Max retry count reached"},
	), tlAt(time.Hour), true)

	if len(v) != 3 {
		t.Fatalf("want Validate and two attempts of Post, got %d: %+v", len(v), v)
	}
	first, second := v[1], v[2]
	if first.State != "Post" || first.Attempt != 1 || first.Err != "timeout" || first.executed() != 500*time.Millisecond {
		t.Errorf("attempt 1: %+v", first)
	}
	if second.Attempt != 2 || second.Err != "timeout again" || second.WaitReason != "retry back-off" ||
		second.waited() != 30*time.Second || second.executed() != 500*time.Millisecond {
		t.Errorf("attempt 2: %+v waited %v executed %v", second, second.waited(), second.executed())
	}
	if len(second.Notes) != 1 || !strings.HasPrefix(second.Notes[0], "FAILED: ") {
		t.Errorf("the failure is noted on the last attempt: %+v", second.Notes)
	}
	vm := buildTimeline(v)
	if !vm.Rows[1].IsErr || !vm.Rows[2].IsErr || vm.Rows[0].IsErr || vm.Rows[2].Attempt != 2 {
		t.Errorf("rows: %+v", vm.Rows)
	}
}

func TestTimelineOfAPanicHasNoPhantomAttempt(t *testing.T) {
	// A refused transition logs an ERROR and then panics, which logs a second.
	// The workflow goes to ERROR and is never retried.
	v := buildTimelineVisits(tlLog(
		[4]string{"0ms", "EXECUTING", "EXECUTING", ""},
		[4]string{"5ms", "ERROR", "Invalid Transition", "transition is not allowed"},
		[4]string{"6ms", "ERROR", "PANIC", "Panic recovered: invalid state transition"},
	), tlAt(time.Hour), true)
	if len(v) != 1 || v[0].Err != "transition is not allowed" || len(v[0].Notes) != 1 {
		t.Fatalf("want one failed visit carrying the panic as a note: %+v", v)
	}
}

func TestTimelineOfAWorkflowStillWaiting(t *testing.T) {
	actions := tlLog(
		[4]string{"0ms", "EXECUTING", "EXECUTING", ""},
		[4]string{"10ms", "TRANSITION", "Init", "From Init to Poll"},
		[4]string{"11ms", "SCHEDULE_ACTIVATION", "Poll", "10m"},
		[4]string{"12ms", "FINISHED", "Poll", "FINISHED"},
	)
	v := buildTimelineVisits(actions, tlAt(4*time.Minute), false)
	if len(v) != 2 || !v[1].Open || v[1].State != "Poll" || !v[1].ExecStart.IsZero() || v[1].End != tlAt(4*time.Minute) {
		t.Fatalf("the current state waits until now: %+v", v)
	}
	if tip := buildTimeline(v).Rows[1].Tip; !strings.Contains(tip, "waiting for 3m 59s so far (next activation 10m)") {
		t.Errorf("tip = %q", tip)
	}
	// Picked up and running right now.
	actions = append(actions, tlLog([4]string{"0ms", "EXECUTING", "EXECUTING", ""})[0])
	actions[len(actions)-1].ID, actions[len(actions)-1].DateTime = 99, tlAt(10*time.Minute)
	v = buildTimelineVisits(actions, tlAt(10*time.Minute+3*time.Second), false)
	if got := v[1]; !got.Open || got.executed() != 3*time.Second {
		t.Fatalf("the current state is executing: %+v", got)
	}
}

func TestTimelineAfterAManualStateChange(t *testing.T) {
	v := buildTimelineVisits(tlLog(
		[4]string{"0ms", "EXECUTING", "EXECUTING", ""},
		[4]string{"10ms", "TRANSITION", "Init", "From Init to Parked"},
		[4]string{"11ms", "FINISHED", "Parked", "FINISHED"},
		[4]string{"1m", "user:LOG", "Parked", "User admin manually changed state to Resume"},
		[4]string{"1m1s", "EXECUTING", "EXECUTING", ""},
		[4]string{"1m1.02s", "TRANSITION", "Resume", "From Resume to Done"},
		[4]string{"1m1.021s", "END", "Done", "workflow complete"},
		[4]string{"1m1.022s", "FINISHED", "Done", "FINISHED"},
	), tlAt(time.Hour), true)
	if len(v) != 4 {
		t.Fatalf("want Init, Parked, Resume, Done; got %+v", v)
	}
	parked, resume := v[1], v[2]
	if parked.State != "Parked" || !parked.ExecStart.IsZero() || len(parked.Notes) != 1 {
		t.Errorf("Parked waited and never ran, and carries the user's note: %+v", parked)
	}
	if resume.State != "Resume" || resume.executed() != 20*time.Millisecond {
		t.Errorf("Resume: %+v", resume)
	}
}

func TestTimelineKeepsTheLastVisitsOfALongHistory(t *testing.T) {
	rows := [][4]string{{"0ms", "EXECUTING", "EXECUTING", ""}}
	for i := 0; i < timelineMaxVisits+50; i++ {
		rows = append(rows, [4]string{time.Duration(i + 1).String(), "TRANSITION", "Loop", "From Loop to Loop"})
	}
	vm := buildTimeline(buildTimelineVisits(tlLog(rows...), tlAt(time.Hour), false))
	if len(vm.Rows) != timelineMaxVisits || vm.Hidden != 51 {
		t.Fatalf("rows %d hidden %d", len(vm.Rows), vm.Hidden)
	}
}

func TestTimelineOfNoActions(t *testing.T) {
	if vm := buildTimeline(buildTimelineVisits(nil, tlAt(0), true)); len(vm.Rows) != 0 {
		t.Fatalf("want no rows: %+v", vm)
	}
	// Every action in the same instant must not divide by zero.
	vm := buildTimeline(buildTimelineVisits(tlLog(
		[4]string{"0ms", "EXECUTING", "EXECUTING", ""},
		[4]string{"0ms", "TRANSITION", "A", "From A to B"},
		[4]string{"0ms", "END", "B", ""},
		[4]string{"0ms", "FINISHED", "B", ""},
	), tlAt(0), true))
	for _, r := range vm.Rows {
		assertNoNaN(t, string(r.Exec)+string(r.Wait))
	}
}

func TestFormatSpan(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                                "0ms",
		300 * time.Microsecond:           "<1ms",
		12 * time.Millisecond:            "12ms",
		1460 * time.Millisecond:          "1.46s",
		30500 * time.Millisecond:         "30.5s",
		3 * time.Minute:                  "3m 0s",
		2*time.Hour + 5*time.Minute:      "2h 5m",
		4*24*time.Hour + 3*time.Hour + 1: "4d 3h",
	} {
		if got := formatSpan(d); got != want {
			t.Errorf("formatSpan(%v) = %q, want %q", d, got, want)
		}
	}
}

// cssWidth reads the width percentage out of a "left:..%;width:..%" style.
func cssWidth(t *testing.T, css template.CSS) float64 {
	t.Helper()
	var l, w float64
	if _, err := fmt.Sscanf(string(css), "left:%f%%;width:%f%%", &l, &w); err != nil {
		t.Fatalf("bad style %q: %v", css, err)
	}
	return w
}
