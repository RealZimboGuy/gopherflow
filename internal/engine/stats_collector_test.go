package engine

import (
	"sync"
	"testing"
)

func TestStatsCollectorCounts(t *testing.T) {
	c := NewStatsCollector()
	c.RunStarted()
	c.RunStarted()
	c.RunStarted()
	c.RunFinished()
	c.RunFinished()
	c.Error()
	c.Retry()
	c.Repair()

	if c.Busy() != 1 {
		t.Fatalf("Busy() = %d, want 1", c.Busy())
	}
	want := StatsSnapshot{RunsFinished: 2, Errors: 1, Retries: 1, Repairs: 1, PeakBusy: 3}
	if got := c.Snapshot(); got != want {
		t.Fatalf("Snapshot() = %+v, want %+v", got, want)
	}
	if got := c.Snapshot(); got != (StatsSnapshot{PeakBusy: 1}) {
		t.Fatalf("second Snapshot() = %+v, want {PeakBusy:1}", got)
	}
}

func TestStatsCollectorNilSafe(t *testing.T) {
	var c *StatsCollector
	c.RunStarted()
	c.RunFinished()
	c.Error()
	c.Retry()
	c.Repair()
	if c.Busy() != 0 {
		t.Fatalf("Busy() on nil = %d", c.Busy())
	}
	if got := c.Snapshot(); got != (StatsSnapshot{}) {
		t.Fatalf("Snapshot() on nil = %+v", got)
	}
}

func TestStatsCollectorConcurrent(t *testing.T) {
	c := NewStatsCollector()
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				c.RunStarted()
				c.RunFinished()
			}
		}()
	}
	wg.Wait()
	if c.Busy() != 0 {
		t.Fatalf("Busy() = %d, want 0", c.Busy())
	}
	s := c.Snapshot()
	if s.RunsFinished != 10000 {
		t.Fatalf("RunsFinished = %d, want 10000", s.RunsFinished)
	}
	if s.PeakBusy < 1 || s.PeakBusy > 50 {
		t.Fatalf("PeakBusy = %d, want 1..50", s.PeakBusy)
	}
}
