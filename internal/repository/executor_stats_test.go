package repository

import (
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

func saveStat(t *testing.T, r *ExecutorStatsRepository, id int64, bucket time.Time, runs int) {
	t.Helper()
	s := &domain.ExecutorStat{ExecutorID: id, Bucket: bucket, RunsFinished: runs,
		Errors: 1, Retries: 2, Repairs: 3, BusyWorkers: 4, QueueDepth: 5}
	if err := r.Save(s); err != nil {
		t.Fatalf("save: %v", err)
	}
}

func TestExecutorStatsSaveAndFindSince(t *testing.T) {
	db, clock := newTestDB(t)
	r := NewExecutorStatsRepository(db, clock)
	T := clock.Now()
	saveStat(t, r, 1, T.Add(-90*time.Minute), 1)
	saveStat(t, r, 1, T.Add(-30*time.Minute), 2)
	saveStat(t, r, 1, T.Add(-1*time.Minute), 3)
	saveStat(t, r, 2, T.Add(-10*time.Minute), 4)

	got, err := r.FindSince([]int64{1, 2}, T.Add(-60*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("want 3 rows, got %d", len(got))
	}
	wantRuns := []int{2, 4, 3}
	wantIDs := []int64{1, 2, 1}
	for i, s := range got {
		if s.RunsFinished != wantRuns[i] || s.ExecutorID != wantIDs[i] {
			t.Errorf("row %d: got id=%d runs=%d", i, s.ExecutorID, s.RunsFinished)
		}
		if s.Errors != 1 || s.Retries != 2 || s.Repairs != 3 || s.BusyWorkers != 4 || s.QueueDepth != 5 {
			t.Errorf("row %d counters not intact: %+v", i, s)
		}
	}
	if !got[0].Bucket.Equal(T.Add(-30 * time.Minute)) {
		t.Errorf("bucket mismatch: %v", got[0].Bucket)
	}

	only2, err := r.FindSince([]int64{2}, T.Add(-60*time.Minute))
	if err != nil || len(only2) != 1 {
		t.Fatalf("executor 2: len=%d err=%v", len(only2), err)
	}
}

func TestExecutorStatsEmptyIDs(t *testing.T) {
	db, clock := newTestDB(t)
	r := NewExecutorStatsRepository(db, clock)
	rows, err := r.FindSince(nil, clock.Now())
	if err != nil || len(rows) != 0 {
		t.Fatalf("FindSince: %v %v", rows, err)
	}
	sums, err := r.SumRunsByExecutor(nil)
	if err != nil || len(sums) != 0 {
		t.Fatalf("SumRunsByExecutor: %v %v", sums, err)
	}
}

func TestExecutorStatsSumRuns(t *testing.T) {
	db, clock := newTestDB(t)
	r := NewExecutorStatsRepository(db, clock)
	T := clock.Now()
	saveStat(t, r, 1, T.Add(-2*time.Minute), 5)
	saveStat(t, r, 1, T.Add(-1*time.Minute), 7)
	saveStat(t, r, 2, T.Add(-1*time.Minute), 3)

	got, err := r.SumRunsByExecutor([]int64{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1] != 12 || got[2] != 3 {
		t.Fatalf("got %v", got)
	}
	if _, ok := got[3]; ok {
		t.Error("id 3 should be absent")
	}
}

func TestExecutorStatsDeleteOlderThan(t *testing.T) {
	db, clock := newTestDB(t)
	r := NewExecutorStatsRepository(db, clock)
	T := clock.Now()
	saveStat(t, r, 1, T.Add(-8*24*time.Hour), 1)
	saveStat(t, r, 1, T.Add(-24*time.Hour), 2)

	n, err := r.DeleteOlderThan(T.Add(-7 * 24 * time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("deleted %d err %v", n, err)
	}
	left, err := r.FindSince([]int64{1}, T.Add(-30*24*time.Hour))
	if err != nil || len(left) != 1 || left[0].RunsFinished != 2 {
		t.Fatalf("left %+v err %v", left, err)
	}
}
