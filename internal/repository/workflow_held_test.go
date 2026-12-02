package repository

import (
	"testing"
	"time"
)

func TestFindAndReleaseHeldWorkflows(t *testing.T) {
	repo, clock := newWorkflowRepo(t)
	now := clock.Now()
	old := formatDateInDatabase(now.Add(-10 * time.Minute))
	fresh := formatDateInDatabase(now.Add(-10 * time.Second))

	// id -> executor, status, modified
	seed := func(ext string, executor any, status, modified string) int64 {
		id, err := repo.Save(newWorkflow(ext))
		if err != nil {
			t.Fatalf("Save: %v", err)
		}
		if _, err := repo.db.Exec(`UPDATE workflow SET executor_id = ?, status = ?, modified = ? WHERE id = ?`, executor, status, modified, id); err != nil {
			t.Fatalf("seed %s: %v", ext, err)
		}
		return id
	}
	executing := seed("held-executing", 7, "EXECUTING", old)
	scheduled := seed("held-scheduled", 7, "SCHEDULED", old)
	inProgress := seed("held-in-progress", 7, "IN_PROGRESS", old)
	seed("recent", 7, "EXECUTING", fresh)
	seed("other-node", 8, "EXECUTING", old)
	seed("finished", 7, "FINISHED", old)
	seed("failed", 7, "FAILED", old)
	seed("unheld", nil, "IN_PROGRESS", old)

	held, err := repo.FindHeldByExecutor(7, now.Add(-5*time.Minute), 100)
	if err != nil {
		t.Fatalf("FindHeldByExecutor: %v", err)
	}
	got := map[int64]bool{}
	for _, wf := range *held {
		got[wf.ID] = true
	}
	if len(got) != 3 || !got[executing] || !got[scheduled] || !got[inProgress] {
		t.Fatalf("held ids = %v, want exactly %d, %d and %d", got, executing, scheduled, inProgress)
	}

	var target = (*held)[0]
	for _, wf := range *held {
		if wf.ID == executing {
			target = wf
		}
	}

	if repo.ReleaseHeldWorkflow(target.ID, 8, target.Modified) {
		t.Error("released a workflow on behalf of an executor that does not hold it")
	}
	if repo.ReleaseHeldWorkflow(target.ID, 7, target.Modified.Add(time.Second)) {
		t.Error("released a workflow whose modified no longer matches")
	}
	if !repo.ReleaseHeldWorkflow(target.ID, 7, target.Modified) {
		t.Fatal("did not release a workflow that is held and unchanged")
	}
	after, err := repo.FindByID(target.ID)
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if after.Status != "IN_PROGRESS" || after.ExecutorID.Valid || !after.NextActivation.Valid {
		t.Errorf("after release: status %s, executor %v, next activation %v; want IN_PROGRESS, none, set",
			after.Status, after.ExecutorID, after.NextActivation)
	}
	if repo.ReleaseHeldWorkflow(target.ID, 7, target.Modified) {
		t.Error("released the same workflow twice")
	}

	clock.Advance(time.Second) // the poller takes workflows due strictly before now
	pending, err := repo.FindPendingWorkflows(100, "default")
	if err != nil {
		t.Fatalf("FindPendingWorkflows: %v", err)
	}
	found := false
	for _, wf := range *pending {
		if wf.ID == target.ID {
			found = true
		}
	}
	if !found {
		t.Error("the released workflow is not offered to the poller")
	}
}
