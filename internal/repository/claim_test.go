package repository

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"
)

func TestClaimQueryPostgres(t *testing.T) {
	withDBType(t, config.DATABASE_TYPE_POSTGRES)
	q := claimSelectQuery(2, fixedClock{t: time.Unix(0, 0)})
	if !strings.Contains(q, "FOR UPDATE SKIP LOCKED") {
		t.Errorf("query lacks FOR UPDATE SKIP LOCKED:\n%s", q)
	}
	if !strings.Contains(q, "priority = $2") || !strings.Contains(q, "workflow_type IN ($3, $4)") {
		t.Errorf("query lacks the type filter:\n%s", q)
	}
}

func TestClaimQueryMySQL(t *testing.T) {
	withDBType(t, config.DATABASE_TYPE_MYSQL)
	q := claimSelectQuery(2, fixedClock{t: time.Unix(0, 0)})
	if !strings.Contains(q, "FOR UPDATE SKIP LOCKED") || !strings.Contains(q, "workflow_type IN (?, ?)") {
		t.Errorf("query:\n%s", q)
	}
}

func TestClaimQuerySQLite(t *testing.T) {
	withDBType(t, config.DATABASE_TYPE_SQLLITE)
	q := claimSelectQuery(1, fixedClock{t: time.Unix(0, 0)})
	if strings.Contains(q, "SKIP LOCKED") {
		t.Errorf("SQLite query uses SKIP LOCKED:\n%s", q)
	}
	if !strings.Contains(q, "workflow_type IN (?)") {
		t.Errorf("query lacks the type filter:\n%s", q)
	}
}

func TestClaimPendingWorkflowsSQLite(t *testing.T) {
	repo, clock := newWorkflowRepo(t)
	due := sql.NullTime{Time: clock.Now().Add(-time.Hour), Valid: true}
	var ids []int64
	for i, typ := range []string{"A", "B", "A"} {
		wf := newWorkflow("ext-claim-" + string(rune('0'+i)))
		wf.WorkflowType = typ
		wf.NextActivation = due
		id, err := repo.Save(wf)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}

	var before []int64
	got, err := repo.ClaimPendingWorkflows(7, "default", []string{"A"}, models.PriorityNormal, 10, func(ids []int64) { before = append(before, ids...) })
	if err != nil {
		t.Fatalf("ClaimPendingWorkflows: %v", err)
	}
	if len(*got) != 2 {
		t.Fatalf("claimed %d workflows, want 2", len(*got))
	}
	for _, wf := range *got {
		if wf.WorkflowType != "A" || wf.Status != "SCHEDULED" || wf.ExecutorID.String != "7" {
			t.Errorf("claimed row %+v; want type A, SCHEDULED, executor 7", wf)
		}
		stored, _ := repo.FindByID(wf.ID)
		if stored.Status != "SCHEDULED" || stored.ExecutorID.String != "7" {
			t.Errorf("stored row %d: status %s executor %v", wf.ID, stored.Status, stored.ExecutorID)
		}
	}
	if len(before) != 2 {
		t.Errorf("beforeClaim saw %v, want the two claimed ids", before)
	}
	if b, _ := repo.FindByID(ids[1]); b.ExecutorID.Valid || b.Status != "NEW" {
		t.Errorf("type B row was claimed: %+v", b)
	}

	// Nothing left of type A, and an empty type list claims nothing.
	if again, err := repo.ClaimPendingWorkflows(7, "default", []string{"A"}, models.PriorityNormal, 10, nil); err != nil || len(*again) != 0 {
		t.Errorf("second claim = %v, %v; want none", again, err)
	}
	if none, err := repo.ClaimPendingWorkflows(7, "default", nil, models.PriorityNormal, 10, nil); err != nil || len(*none) != 0 {
		t.Errorf("claim with no types = %v, %v; want none", none, err)
	}
}

func TestClaimFiltersByPriority(t *testing.T) {
	repo, clock := newWorkflowRepo(t)
	due := sql.NullTime{Time: clock.Now().Add(-time.Hour), Valid: true}
	for i, p := range []int{models.PriorityNormal, models.PriorityLow, models.PriorityNormal, models.PriorityLow} {
		wf := newWorkflow("ext-prio-" + string(rune('0'+i)))
		wf.WorkflowType = "A"
		wf.NextActivation = due
		wf.Priority = p
		if _, err := repo.Save(wf); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []int{models.PriorityNormal, models.PriorityLow} {
		got, err := repo.ClaimPendingWorkflows(7, "default", []string{"A"}, p, 10, nil)
		if err != nil || len(*got) != 2 {
			t.Fatalf("claim priority %d = %v, %v; want 2 rows", p, got, err)
		}
		for _, wf := range *got {
			if wf.Priority != p {
				t.Errorf("claim priority %d returned row with priority %d", p, wf.Priority)
			}
		}
	}
}

// The claim must use the partial index over claimable rows, so finished history never sits in its range.
func TestClaimUsesClaimableIndex(t *testing.T) {
	repo, clock := newWorkflowRepo(t)
	rows, err := repo.db.Query(`EXPLAIN QUERY PLAN `+claimSelectQuery(1, clock), "default", models.PriorityNormal, "A", 10)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	if !strings.Contains(plan.String(), "idx_workflow_claimable") {
		t.Errorf("claim does not use idx_workflow_claimable:\n%s", plan.String())
	}
}
