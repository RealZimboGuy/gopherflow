package web

import (
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

const (
	// A wait longer than this is drawn at a fixed width with a break mark, so
	// that minutes of waiting do not squash milliseconds of work to nothing.
	timelineLongWait = 2 * time.Second
	// Each shortened wait takes this share of the time that is drawn to scale.
	timelineBreakShare = 0.22
	timelineMaxVisits  = 200
	timelineMaxNotes   = 6
	// Above this many shortened waits the axis stops labelling them.
	timelineMaxBreakLabels = 4
)

// timelineVisit is one stay in a state: an optional wait (from entering the
// state until a worker starts its method) followed by the method's execution.
type timelineVisit struct {
	State      string
	Attempt    int       // 0 unless the state was retried; then 1, 2, 3...
	Enter      time.Time // when the workflow arrived in the state
	ExecStart  time.Time // zero when the state's method never ran in this visit
	End        time.Time
	Err        string
	WaitReason string
	Notes      []string
	Terminal   bool // the workflow ended here
	Open       bool // still the current state; End is "now"
}

func (v timelineVisit) waitEnd() time.Time {
	if v.ExecStart.IsZero() {
		return v.End
	}
	return v.ExecStart
}

func (v timelineVisit) waited() time.Duration { return v.waitEnd().Sub(v.Enter) }

func (v timelineVisit) executed() time.Duration {
	if v.ExecStart.IsZero() {
		return 0
	}
	return v.End.Sub(v.ExecStart)
}

// buildTimelineVisits turns a workflow's action log into state visits. The
// executor writes, per run: SCHEDULED, EXECUTING, then for each state method
// that returns a TRANSITION (Name is the state that ran), and finally FINISHED.
// A method that fails writes ERROR and then RETRY or FAILED instead. So the
// time between EXECUTING/TRANSITION and the next TRANSITION/ERROR is a state
// executing, and the time between FINISHED/ERROR and the next EXECUTING is the
// workflow waiting in its current state.
//
// atRest says the workflow is FINISHED, FAILED or ERROR; otherwise the last
// visit is still open and runs to now.
func buildTimelineVisits(actions []domain.WorkflowAction, now time.Time, atRest bool) []timelineVisit {
	acts := make([]domain.WorkflowAction, len(actions))
	copy(acts, actions)
	sort.SliceStable(acts, func(i, j int) bool { return acts[i].ID < acts[j].ID })

	var (
		visits   []timelineVisit
		cur      *timelineVisit
		inRun    bool
		runStart time.Time
	)
	open := func(state string, at time.Time) { cur = &timelineVisit{State: state, Enter: at} }
	push := func(end time.Time) {
		if end.Before(cur.Enter) {
			end = cur.Enter
		}
		cur.End = end
		visits = append(visits, *cur)
		cur = nil
	}
	note := func(v *timelineVisit, text string) {
		if v != nil && text != "" {
			v.Notes = append(v.Notes, text)
		}
	}
	last := func() *timelineVisit {
		if len(visits) == 0 {
			return nil
		}
		return &visits[len(visits)-1]
	}
	// again closes the current visit as failed and opens the next attempt.
	again := func(at time.Time, errText string) {
		if cur.ExecStart.IsZero() {
			cur.ExecStart = cur.Enter
		}
		cur.Err = errText
		if cur.Attempt == 0 {
			cur.Attempt = 1
		}
		state, attempt := cur.State, cur.Attempt
		push(at)
		open(state, at)
		cur.Attempt = attempt + 1
	}

	for _, a := range acts {
		t := a.DateTime
		switch a.Type {
		case "SCHEDULED", "STARTING":
			if cur == nil {
				open("", t)
			}
		case "EXECUTING":
			if cur == nil {
				open("", t)
			}
			if cur.ExecStart.IsZero() {
				cur.ExecStart = t
			}
			inRun, runStart = true, t
		case "TRANSITION":
			from := a.Name
			prefix := "From " + from + " to "
			if from == "" || !strings.HasPrefix(a.Text, prefix) {
				continue
			}
			to := strings.TrimPrefix(a.Text, prefix)
			if cur == nil {
				open(from, t)
			}
			if cur.State == "" {
				cur.State = from
			} else if cur.State != from {
				// The state was changed by hand while it waited: the state we
				// expected never ran, and this run executed another one.
				cur.ExecStart = time.Time{}
				at := runStart
				if at.IsZero() || at.Before(cur.Enter) {
					at = t
				}
				push(at)
				open(from, at)
			}
			if cur.ExecStart.IsZero() {
				cur.ExecStart = cur.Enter
			}
			push(t)
			open(to, t)
			if inRun {
				cur.ExecStart = t // the next method starts at once; FINISHED undoes this
			}
		case "ERROR":
			if cur == nil {
				open(a.Name, t)
			}
			if cur.State == "" {
				cur.State = a.Name
			}
			if prev := last(); !inRun && cur.ExecStart.IsZero() && prev != nil && prev.Err != "" && prev.State == cur.State {
				// A second error from the same failed run (a refused
				// transition is logged, then the panic it raises).
				note(prev, a.Text)
				continue
			}
			again(t, a.Text)
			inRun = false
		case "RETRY":
			if cur != nil {
				cur.WaitReason = "retry back-off"
			}
		case "FAILED":
			note(last(), "FAILED: "+a.Text)
			cur = nil
			inRun = false
		case "REPAIRED":
			if cur != nil && inRun && !cur.ExecStart.IsZero() {
				again(t, "interrupted: "+a.Text)
				cur.WaitReason = "released by repair"
			} else {
				note(cur, "REPAIRED: "+a.Text)
			}
			inRun = false
		case "SCHEDULE_ACTIVATION":
			if cur != nil {
				// A time is logged with Go's monotonic reading; drop it.
				text, _, _ := strings.Cut(a.Text, " m=")
				cur.WaitReason = "next activation " + text
			}
		case "END":
			if cur != nil {
				cur.Terminal = true
			}
		case "FINISHED":
			inRun = false
			if cur == nil {
				continue
			}
			cur.ExecStart = time.Time{}
			if cur.Terminal {
				push(cur.Enter)
			}
		case "LOG":
			// A state's log line is written just after its transition, so in a
			// run it belongs to the visit that has just closed. A line written
			// by a user (executor 0) belongs to the state that is waiting.
			if inRun && a.ExecutorID != 0 && last() != nil {
				note(last(), a.Text)
			} else if cur != nil {
				note(cur, a.Text)
			} else {
				note(last(), a.Text)
			}
		default:
			text := a.Type + ": " + a.Text
			if cur != nil {
				note(cur, text)
			} else {
				note(last(), text)
			}
		}
	}

	if cur != nil {
		prev := last()
		switch {
		case !atRest:
			cur.Open = true
			push(now)
		case prev != nil && prev.Err != "" && prev.State == cur.State && cur.ExecStart.IsZero():
			// The attempt that would have followed an error never happened.
		case cur.State != "":
			cur.ExecStart = time.Time{}
			cur.Terminal = true
			push(cur.Enter)
		}
	}
	return visits
}

type timelineBreak struct {
	Style template.CSS
	Label string
}

type timelineRow struct {
	State    string
	Attempt  int
	HasWait  bool
	HasExec  bool
	IsErr    bool
	Marker   bool // the state was reached but its method did not run
	Open     bool
	Wait     template.CSS
	Exec     template.CSS
	Breaks   []template.CSS
	Duration string
	Tip      string
}

type timelineVM struct {
	Rows      []timelineRow
	Breaks    []timelineBreak
	Start     string
	End       string
	Total     string
	Executing string
	Waiting   string
	Hidden    int // earlier visits left out
}

// buildTimeline lays the visits out on a time axis in percent. Time is drawn
// to scale, except that each wait longer than timelineLongWait takes a fixed
// share of the width and is marked with a break.
func buildTimeline(visits []timelineVisit) timelineVM {
	var vm timelineVM
	if len(visits) == 0 {
		return vm
	}
	if len(visits) > timelineMaxVisits {
		vm.Hidden = len(visits) - timelineMaxVisits
		visits = visits[vm.Hidden:]
	}
	start, end := visits[0].Enter, visits[len(visits)-1].End

	type span struct{ a, b time.Duration }
	var longs []span
	var long, executing, waiting time.Duration
	for _, v := range visits {
		executing += v.executed()
		waiting += v.waited()
		if v.waited() > timelineLongWait {
			longs = append(longs, span{v.Enter.Sub(start), v.waitEnd().Sub(start)})
			long += v.waited()
		}
	}
	linear := float64(end.Sub(start) - long)
	if linear < float64(time.Millisecond) {
		linear = float64(time.Millisecond)
	}
	slice := linear * timelineBreakShare
	total := linear + slice*float64(len(longs))
	pos := func(t time.Time) float64 {
		d := float64(t.Sub(start))
		x := d
		for _, l := range longs {
			a, b := float64(l.a), float64(l.b)
			switch {
			case d >= b:
				x += slice - (b - a)
			case d > a:
				x += (d-a)/(b-a)*slice - (d - a)
			}
		}
		p := x / total * 100
		return max(0, min(100, p))
	}
	bar := func(a, b time.Time) template.CSS {
		l := pos(a)
		return template.CSS(fmt.Sprintf("left:%.2f%%;width:%.2f%%", l, pos(b)-l))
	}

	layout := "15:04:05"
	if y1, m1, d1 := start.Local().Date(); !func() bool { y2, m2, d2 := end.Local().Date(); return y1 == y2 && m1 == m2 && d1 == d2 }() {
		layout = "2006-01-02 15:04:05"
	}
	vm.Start, vm.End = start.Local().Format(layout), end.Local().Format(layout)
	vm.Total, vm.Executing, vm.Waiting = formatSpan(end.Sub(start)), formatSpan(executing), formatSpan(waiting)

	for _, v := range visits {
		row := timelineRow{State: v.State, Attempt: v.Attempt, IsErr: v.Err != "", Open: v.Open}
		if row.State == "" {
			row.State = "(unknown state)"
		}
		tip := []string{row.State}
		if v.Attempt > 0 {
			tip[0] += fmt.Sprintf(" · attempt %d", v.Attempt)
		}
		tip = append(tip, "entered "+v.Enter.Local().Format("15:04:05.000"))
		if w := v.waited(); w > 0 {
			row.HasWait = true
			row.Wait = bar(v.Enter, v.waitEnd())
			line := "waited " + formatSpan(w)
			if v.Open && v.ExecStart.IsZero() {
				line = "waiting for " + formatSpan(w) + " so far"
			}
			if v.WaitReason != "" {
				line += " (" + v.WaitReason + ")"
			}
			tip = append(tip, line)
			if w > timelineLongWait {
				mid := (pos(v.Enter) + pos(v.waitEnd())) / 2
				row.Breaks = append(row.Breaks, template.CSS(fmt.Sprintf("left:%.2f%%", mid)))
				vm.Breaks = append(vm.Breaks, timelineBreak{Style: template.CSS(fmt.Sprintf("left:%.2f%%", mid)), Label: formatSpan(w)})
			}
		}
		if !v.ExecStart.IsZero() {
			row.HasExec = true
			row.Exec = bar(v.ExecStart, v.End)
			line := "executed " + formatSpan(v.executed())
			if v.Open {
				line = "executing for " + formatSpan(v.executed()) + " so far"
			}
			tip = append(tip, line)
		} else {
			row.Marker = !v.Open
			row.Exec = template.CSS(fmt.Sprintf("left:%.2f%%", pos(v.End)))
			if v.Terminal {
				tip = append(tip, "the workflow ended here")
			} else if !v.Open {
				tip = append(tip, "left without running")
			}
		}
		if v.Err != "" {
			tip = append(tip, "error: "+v.Err)
		}
		for i, n := range v.Notes {
			if i == timelineMaxNotes {
				tip = append(tip, fmt.Sprintf("… and %d more", len(v.Notes)-i))
				break
			}
			tip = append(tip, "· "+n)
		}
		row.Tip = strings.Join(tip, "\n")
		row.Duration = formatSpan(v.End.Sub(v.Enter))
		if row.Marker {
			row.Duration = ""
		}
		vm.Rows = append(vm.Rows, row)
	}
	if len(vm.Breaks) > timelineMaxBreakLabels {
		vm.Breaks = nil // too many to label without overlapping; each row still shows its own
	}
	return vm
}

// formatSpan prints a duration the way the console shows them: 12ms, 1.46s,
// 30.5s, 3m 0s, 2h 5m, 4d 3h.
func formatSpan(d time.Duration) string {
	switch {
	case d <= 0:
		return "0ms"
	case d < time.Millisecond:
		return "<1ms"
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < 10*time.Second:
		return fmt.Sprintf("%.2fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%dm %ds", int(d.Minutes()), int(d.Seconds())%60)
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
