package repository

import (
	"database/sql"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

func TestSaveAndFindKeepPriority(t *testing.T) {
	repo, _ := newWorkflowRepo(t)
	parent := newWorkflow("ext-parent")
	parentID, err := repo.Save(parent)
	if err != nil {
		t.Fatalf("Save parent: %v", err)
	}
	wf := newWorkflow("ext-low")
	wf.Priority = models.PriorityLow
	wf.ParentWorkflowID.Int64, wf.ParentWorkflowID.Valid = parentID, true
	id, err := repo.Save(wf)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}

	if got, err := repo.FindByID(id); err != nil || got.Priority != models.PriorityLow {
		t.Errorf("FindByID priority = %v, %v; want low", got, err)
	}
	if got, err := repo.FindByExternalId("ext-low"); err != nil || got.Priority != models.PriorityLow {
		t.Errorf("FindByExternalId priority = %v, %v; want low", got, err)
	}
	found, err := repo.SearchWorkflows(models.SearchWorkflowRequest{ExternalID: "ext-low"})
	if err != nil || len(*found) != 1 || (*found)[0].Priority != models.PriorityLow {
		t.Errorf("SearchWorkflows = %v, %v; want one low workflow", found, err)
	}
	kids, err := repo.GetChildrenByParentID(parentID, false)
	if err != nil || len(*kids) != 1 || (*kids)[0].Priority != models.PriorityLow {
		t.Errorf("GetChildrenByParentID = %v, %v; want one low child", kids, err)
	}
	if got, _ := repo.FindByID(parentID); got.Priority != models.PriorityNormal {
		t.Errorf("parent priority = %d, want normal", got.Priority)
	}
}

func TestArchiveRestoreKeepsPriority(t *testing.T) {
	r, db, clock := newArchiveRepo(t)
	id := insertWF(t, db, "FINISHED", "default", clock.Now().Add(-40*day), 0)
	if _, err := db.Exec(`UPDATE workflow SET priority = 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if n, err := r.ArchiveBatch("default", clock.Now().Add(-30*day), 10); err != nil || n != 1 {
		t.Fatalf("ArchiveBatch = %d, %v", n, err)
	}
	archived, err := r.FindArchivedByID(id)
	if err != nil || archived.Priority != models.PriorityLow {
		t.Fatalf("archived priority = %v, %v; want low", archived, err)
	}
	if err := r.Restore(id, "tester"); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if c := count(t, db, `SELECT COUNT(*) FROM workflow WHERE id = ? AND priority = 1`, id); c != 1 {
		t.Fatal("restored workflow lost its priority")
	}
}

func TestSearchFiltersByPriority(t *testing.T) {
	repo, _ := newWorkflowRepo(t)
	for i, p := range []int{models.PriorityNormal, models.PriorityLow, models.PriorityLow} {
		wf := newWorkflow("ext-s-" + string(rune('0'+i)))
		wf.Priority = p
		if _, err := repo.Save(wf); err != nil {
			t.Fatal(err)
		}
	}
	for prio, want := range map[string]int{"low": 2, "normal": 1, "": 3} {
		got, err := repo.SearchWorkflows(models.SearchWorkflowRequest{Priority: prio})
		if err != nil || len(*got) != want {
			t.Errorf("search priority %q = %v, %v; want %d rows", prio, got, err, want)
		}
	}
}

func TestOverdueSummarySplitsByPriority(t *testing.T) {
	repo, clock := newWorkflowRepo(t)
	for i, p := range []int{models.PriorityNormal, models.PriorityLow, models.PriorityLow} {
		wf := newWorkflow("ext-o-" + string(rune('0'+i)))
		wf.Priority = p
		wf.NextActivation = sql.NullTime{Time: clock.Now().Add(-time.Minute), Valid: true}
		if _, err := repo.Save(wf); err != nil {
			t.Fatal(err)
		}
	}
	if n, _, err := repo.GetOverdueSummary(models.PriorityNormal); err != nil || n != 1 {
		t.Errorf("normal overdue = %d, %v; want 1", n, err)
	}
	if n, _, err := repo.GetOverdueSummary(models.PriorityLow); err != nil || n != 2 {
		t.Errorf("low waiting = %d, %v; want 2", n, err)
	}
}
