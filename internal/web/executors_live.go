package web

import (
	"database/sql"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/controllers"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

const (
	executorsLookback   = 48 * time.Hour
	statsLookbackMargin = time.Minute // a node may flush shortly after its last heartbeat
	maxExecutingRows    = 200
)

// executorsHandler renders the page shell; the cards load from /executors/live.
func (wc *WebController) executorsHandler(w http.ResponseWriter, r *http.Request) {
	data := struct {
		Title       string
		CurrentPath string
		IsAdmin     bool
	}{Title: "Executors", CurrentPath: r.URL.Path, IsAdmin: controllers.IsAdmin(r)}
	tmpl, err := template.New("").Funcs(template.FuncMap{"hasPrefix": hasPrefix}).ParseFS(
		templatesFS,
		"templates/fragments/header.html",
		"templates/fragments/nav.html",
		"templates/fragments/chart_tip.html",
		"templates/executors/executors.html",
	)
	if err != nil {
		slog.Error("Failed to parse executors template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := tmpl.ExecuteTemplate(w, "executors", data); err != nil {
		slog.Error("Failed to execute executors template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

// executorsLiveHandler renders the auto-refreshing node cards fragment.
func (wc *WebController) executorsLiveHandler(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	in := executorsLiveInput{Now: now}

	execs, err := wc.manager.ListExecutorsActiveSince(now.Add(-executorsLookback))
	if err != nil {
		slog.Error("Failed to list executors", "error", err)
		http.Error(w, "Failed to load executors", http.StatusInternalServerError)
		return
	}
	in.Executors = execs

	statsSince := statsWindowStart(now)
	var statIDs, liveIDs, stoppedIDs []int64
	for _, e := range execs {
		if now.Sub(e.LastActive) < liveWindow {
			liveIDs = append(liveIDs, e.ID)
		} else {
			stoppedIDs = append(stoppedIDs, e.ID)
		}
		if !e.LastActive.Before(statsSince.Add(-statsLookbackMargin)) {
			statIDs = append(statIDs, e.ID)
		}
	}

	if len(statIDs) > 0 {
		if in.Stats, err = wc.manager.ExecutorStatsSince(statIDs, statsSince); err != nil {
			slog.Error("Failed to load executor stats", "error", err)
			http.Error(w, "Failed to load executor stats", http.StatusInternalServerError)
			return
		}
	}
	if len(liveIDs) > 0 {
		executing, err := wc.manager.ExecutingByExecutors(liveIDs, maxExecutingRows)
		if err != nil {
			slog.Error("Failed to load executing workflows", "error", err)
			http.Error(w, "Failed to load executing workflows", http.StatusInternalServerError)
			return
		}
		if executing != nil {
			in.Executing = *executing
		}
	}
	if len(stoppedIDs) > 0 {
		// Only the newest stopped executors are listed, so only they need totals.
		if in.RunTotals, err = wc.manager.ExecutorRunTotals(newestIDs(stoppedIDs, maxStoppedRows)); err != nil {
			slog.Error("Failed to load executor run totals", "error", err)
			http.Error(w, "Failed to load executor run totals", http.StatusInternalServerError)
			return
		}
	}
	if in.OverdueCount, in.OverdueOldest, err = wc.manager.OverdueSummary(); err != nil {
		slog.Error("Failed to load overdue summary", "error", err)
		http.Error(w, "Failed to load overdue summary", http.StatusInternalServerError)
		return
	}
	if in.LowWaitingCount, in.LowWaitingOldest, err = wc.manager.LowWaitingSummary(); err != nil {
		slog.Error("Failed to load low-priority summary", "error", err)
		http.Error(w, "Failed to load low-priority summary", http.StatusInternalServerError)
		return
	}

	funcs := template.FuncMap{
		"sub":      func(a, b int) int { return a - b },
		"clampPct": func(v int) int { return clampInt(v, 0, 100) },
	}
	tmpl, err := template.New("").Funcs(funcs).ParseFS(templatesFS, "templates/executors/live.html")
	if err != nil {
		slog.Error("Failed to parse executors live template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := tmpl.ExecuteTemplate(w, "executors_live", buildExecutorsLiveVM(in)); err != nil {
		slog.Error("Failed to execute executors live template", "error", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
}

// executorsLiveInput is the data the executors page loads from the database.
type executorsLiveInput struct {
	Now           time.Time
	Executors     []*domain.Executor    // heartbeat within the last 48h
	Stats         []domain.ExecutorStat // since statsWindowStart(Now), any executor
	Executing     []domain.Workflow     // EXECUTING on live executors, longest in step first
	RunTotals     map[int64]int64       // retained runs, newest stopped executors
	OverdueCount  int                   // normal priority only; capped at overdueDisplayCap+1
	OverdueOldest sql.NullTime
	// LowWaitingCount and LowWaitingOldest describe due low-priority work, which is expected to wait.
	LowWaitingCount  int
	LowWaitingOldest sql.NullTime
}

type executorsLiveVM struct {
	LiveCount, RegisteredCount      int
	BusyTotal, WorkerTotal, BusyPct int // busy workers at last heartbeat
	PeakTotal                       int // sum of live nodes' PeakBusy
	RunsPerMin                      int
	ThroughputSpark, ClusterChart   template.HTML
	Errors15, Retries15, Repairs15  int
	OverdueCount                    int
	OverdueText                     string // OverdueCount, or "10000+" past the cap
	OverdueOldest                   string // "" when none, else e.g. "9s"
	LowWaitingCount                 int
	LowWaitingText                  string // like OverdueText, for due low-priority work
	LowWaitingOldest                string
	Nodes                           []nodeCardVM
	Stopped                         []stoppedRowVM
}

type nodeCardVM struct {
	ID                             int64
	Name, Group, Version           string // "–" when unknown
	Uptime, LastAlive              string
	Busy, WorkerCount              int      // Busy is the heartbeat sample
	PeakBusy                       int      // max busy in the last 2 min, at least Busy
	Slots                          []string // len == WorkerCount, slotBusy/slotPeak/slotIdle classes
	KnownCapacity, Hot             bool
	Queue, QueueCapacity, QueuePct int // QueuePct clamped 0..100
	RunsPerMin, ErrorsHour         int
	Spark                          template.HTML
	Running                        []runningRowVM // max 5
	MoreRunning                    int
}

type runningRowVM struct {
	ID                          int64
	WorkflowType, State, InStep string
}

type stoppedRowVM struct {
	ID                                      int64
	Group, Name, Started, RanFor, LastAlive string
	Runs                                    int64
}

const (
	liveWindow      = 2 * time.Minute
	statSlots       = 60
	maxRunningRows  = 5
	maxStoppedRows  = 50
	sparkColor      = "#06b6d4"
	unknownText     = "–"
	stoppedTimeFmt  = "2006-01-02 15:04:05"
	runsAverageSpan = 5 * time.Minute
	problemSpan     = 15 * time.Minute
	peakBusySpan    = 2 * time.Minute

	// overdueDisplayCap matches the repository's overdue count cap: a count
	// above it means "more than this many".
	overdueDisplayCap = 10000

	// Worker square classes: busy at last heartbeat, busy only at the recent
	// peak, idle.
	slotBusy = "bg-cyan-500"
	slotPeak = "bg-cyan-200"
	slotIdle = "bg-slate-200"
)

// buildExecutorsLiveVM turns already-loaded data into the page view model.
// It is pure: the current time comes from in.Now.
func buildExecutorsLiveVM(in executorsLiveInput) executorsLiveVM {
	vm := executorsLiveVM{RegisteredCount: len(in.Executors), OverdueCount: in.OverdueCount, OverdueText: strconv.Itoa(in.OverdueCount)}
	if in.OverdueCount > overdueDisplayCap {
		vm.OverdueText = strconv.Itoa(overdueDisplayCap) + "+"
	}
	if in.OverdueOldest.Valid {
		vm.OverdueOldest = formatDuration(in.Now.Sub(in.OverdueOldest.Time))
	}
	vm.LowWaitingCount, vm.LowWaitingText = in.LowWaitingCount, strconv.Itoa(in.LowWaitingCount)
	if in.LowWaitingCount > overdueDisplayCap {
		vm.LowWaitingText = strconv.Itoa(overdueDisplayCap) + "+"
	}
	if in.LowWaitingOldest.Valid {
		vm.LowWaitingOldest = formatDuration(in.Now.Sub(in.LowWaitingOldest.Time))
	}

	var live, stopped []*domain.Executor
	for _, e := range in.Executors {
		if in.Now.Sub(e.LastActive) < liveWindow {
			live = append(live, e)
		} else {
			stopped = append(stopped, e)
		}
	}
	sort.SliceStable(live, func(i, j int) bool { return live[i].ID > live[j].ID })
	sort.SliceStable(stopped, func(i, j int) bool { return stopped[i].ID > stopped[j].ID })
	vm.LiveCount = len(live)

	// Stats: cluster and per-executor series, 60 one-minute slots ending at the
	// last complete minute. The current minute is left out of the charts because
	// it stays empty until each node's next flush, but it still counts in the
	// 5 and 15 minute totals.
	nowMin := in.Now.Truncate(time.Minute)
	windowStart := statsWindowStart(in.Now)
	cluster := newSeries()
	perNode := map[int64]*series{}
	runs5 := map[int64]int{}
	errs60 := map[int64]int{}
	peak := map[int64]int{}
	clusterRuns5 := 0
	for _, s := range in.Stats {
		if s.Bucket.Truncate(time.Minute).After(nowMin) {
			continue // future clock skew
		}
		if s.Bucket.After(in.Now.Add(-runsAverageSpan)) {
			runs5[s.ExecutorID] += s.RunsFinished
			clusterRuns5 += s.RunsFinished
		}
		if s.Bucket.After(in.Now.Add(-problemSpan)) {
			vm.Errors15 += s.Errors
			vm.Retries15 += s.Retries
			vm.Repairs15 += s.Repairs
		}
		if s.Bucket.After(in.Now.Add(-peakBusySpan)) && s.BusyWorkers > peak[s.ExecutorID] {
			peak[s.ExecutorID] = s.BusyWorkers
		}
		idx := int(s.Bucket.Truncate(time.Minute).Sub(windowStart) / time.Minute)
		if idx < 0 || idx >= statSlots {
			continue // older than the window, or the current minute
		}
		cluster.add(idx, s.RunsFinished, s.Errors)
		ns := perNode[s.ExecutorID]
		if ns == nil {
			ns = newSeries()
			perNode[s.ExecutorID] = ns
		}
		ns.add(idx, s.RunsFinished, s.Errors)
		errs60[s.ExecutorID] += s.Errors
	}
	vm.RunsPerMin = roundDiv(clusterRuns5, 5)
	vm.ThroughputSpark = sparklineSVG(cluster.runs, 28, sparkColor)
	minutes := make([]string, statSlots)
	for i := range minutes {
		minutes[i] = windowStart.Add(time.Duration(i) * time.Minute).Local().Format("15:04")
	}
	vm.ClusterChart = barChart(cluster.runs, cluster.errs, 130, minutes)

	// Executing workflows grouped by node, longest in step (oldest Modified) first.
	byNode := map[string][]domain.Workflow{}
	for _, w := range in.Executing {
		if w.ExecutorID.Valid {
			byNode[w.ExecutorID.String] = append(byNode[w.ExecutorID.String], w)
		}
	}

	for _, e := range live {
		n := nodeCardVM{
			ID: e.ID, Name: e.Name,
			Group: orUnknown(e.Group), Version: orUnknown(e.Version),
			Uptime:    formatDuration(in.Now.Sub(e.Started)),
			LastAlive: agoText(in.Now.Sub(e.LastActive)),
			Busy:      e.BusyWorkers, WorkerCount: e.WorkerCount,
			PeakBusy:      max(peak[e.ID], e.BusyWorkers),
			KnownCapacity: e.WorkerCount > 0,
			Queue:         e.QueueDepth, QueueCapacity: e.QueueCapacity,
			RunsPerMin: roundDiv(runs5[e.ID], 5),
			ErrorsHour: errs60[e.ID],
		}
		if e.WorkerCount > 0 {
			n.Slots = make([]string, e.WorkerCount)
			for i := range n.Slots {
				switch {
				case i < n.Busy:
					n.Slots[i] = slotBusy
				case i < n.PeakBusy:
					n.Slots[i] = slotPeak
				default:
					n.Slots[i] = slotIdle
				}
			}
			n.Hot = e.BusyWorkers*100 >= 90*e.WorkerCount
		}
		if e.QueueCapacity > 0 {
			n.QueuePct = clampInt(roundDiv(e.QueueDepth*100, e.QueueCapacity), 0, 100)
		}
		ns := perNode[e.ID]
		if ns == nil {
			ns = newSeries()
		}
		n.Spark = sparklineSVG(ns.runs, 40, sparkColor)

		rows := byNode[strconv.FormatInt(e.ID, 10)]
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Modified.Before(rows[j].Modified) })
		for i, w := range rows {
			if i >= maxRunningRows {
				n.MoreRunning = len(rows) - maxRunningRows
				break
			}
			n.Running = append(n.Running, runningRowVM{
				ID: w.ID, WorkflowType: w.WorkflowType, State: w.State,
				InStep: formatDuration(in.Now.Sub(w.Modified)),
			})
		}
		vm.BusyTotal += e.BusyWorkers
		vm.PeakTotal += n.PeakBusy
		vm.WorkerTotal += e.WorkerCount
		vm.Nodes = append(vm.Nodes, n)
	}
	vm.BusyPct = roundDiv(vm.BusyTotal*100, vm.WorkerTotal)

	for i, e := range stopped {
		if i >= maxStoppedRows {
			break
		}
		vm.Stopped = append(vm.Stopped, stoppedRowVM{
			ID: e.ID, Group: orUnknown(e.Group), Name: e.Name,
			Started:   e.Started.Local().Format(stoppedTimeFmt),
			RanFor:    formatDuration(e.LastActive.Sub(e.Started)),
			LastAlive: agoText(in.Now.Sub(e.LastActive)),
			Runs:      in.RunTotals[e.ID],
		})
	}
	return vm
}

// statsWindowStart is the start of the chart's first one-minute slot: the
// window is the statSlots complete minutes before the current one. The handler
// loads stats from here so the leftmost bar is always complete.
func statsWindowStart(now time.Time) time.Time {
	return now.Truncate(time.Minute).Add(-statSlots * time.Minute)
}

// newestIDs returns up to n of ids, highest (newest) first, without
// modifying ids.
func newestIDs(ids []int64, n int) []int64 {
	sorted := append([]int64(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] > sorted[j] })
	if len(sorted) > n {
		sorted = sorted[:n]
	}
	return sorted
}

// series is a 60-slot per-minute pair of run and error counts, oldest first.
type series struct{ runs, errs []int }

func newSeries() *series {
	return &series{runs: make([]int, statSlots), errs: make([]int, statSlots)}
}

func (s *series) add(idx, runs, errs int) {
	s.runs[idx] += runs
	s.errs[idx] += errs
}

func orUnknown(s string) string {
	if s == "" {
		return unknownText
	}
	return s
}

// roundDiv divides to the nearest integer; a zero or negative divisor yields 0.
func roundDiv(a, b int) int {
	if b <= 0 {
		return 0
	}
	return (a + b/2) / b
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// agoText renders an elapsed time as "12s ago"; friendlyTimeAgo delegates to it.
func agoText(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// formatDuration renders "9s", "21m", "1h 21m" or "2d 3h"; negatives are "0s".
func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}
