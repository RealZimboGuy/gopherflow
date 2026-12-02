package engine

import "sync/atomic"

// StatsSnapshot holds the counters accumulated since the previous Snapshot call.
type StatsSnapshot struct {
	RunsFinished, Errors, Retries, Repairs, PeakBusy int
}

// StatsCollector counts one engine node's workflow activity in memory.
// All methods are safe for concurrent use and safe on a nil receiver.
type StatsCollector struct {
	busy    atomic.Int64
	peak    atomic.Int64
	runs    atomic.Int64
	errors  atomic.Int64
	retries atomic.Int64
	repairs atomic.Int64
}

func NewStatsCollector() *StatsCollector { return &StatsCollector{} }

// RunStarted marks a workflow run as in progress and raises the peak if needed.
func (c *StatsCollector) RunStarted() {
	if c == nil {
		return
	}
	c.raisePeak(c.busy.Add(1))
}

// raisePeak lifts the peak to b unless it is already at least b.
func (c *StatsCollector) raisePeak(b int64) {
	for {
		p := c.peak.Load()
		if b <= p || c.peak.CompareAndSwap(p, b) {
			return
		}
	}
}

// RunFinished marks a workflow run as complete.
func (c *StatsCollector) RunFinished() {
	if c == nil {
		return
	}
	c.busy.Add(-1)
	c.runs.Add(1)
}

func (c *StatsCollector) Error() {
	if c != nil {
		c.errors.Add(1)
	}
}

func (c *StatsCollector) Retry() {
	if c != nil {
		c.retries.Add(1)
	}
}

func (c *StatsCollector) Repair() {
	if c != nil {
		c.repairs.Add(1)
	}
}

// Busy returns the number of runs currently in progress.
func (c *StatsCollector) Busy() int {
	if c == nil {
		return 0
	}
	return int(c.busy.Load())
}

// Snapshot returns the counters since the last call and resets them.
// The peak restarts from the current busy count.
func (c *StatsCollector) Snapshot() StatsSnapshot {
	if c == nil {
		return StatsSnapshot{}
	}
	return StatsSnapshot{
		RunsFinished: int(c.runs.Swap(0)),
		Errors:       int(c.errors.Swap(0)),
		Retries:      int(c.retries.Swap(0)),
		Repairs:      int(c.repairs.Swap(0)),
		PeakBusy:     int(c.resetPeak()),
	}
}

// resetPeak restarts the peak from the current busy count and returns the
// old peak. The compare-and-swap retries if a RunStarted raised the peak in
// between, so that peak is not lost; the final raise covers a RunStarted
// that saw the old, higher peak and so left it alone.
func (c *StatsCollector) resetPeak() int64 {
	for {
		p := c.peak.Load()
		if c.peak.CompareAndSwap(p, c.busy.Load()) {
			c.raisePeak(c.busy.Load())
			return p
		}
	}
}
