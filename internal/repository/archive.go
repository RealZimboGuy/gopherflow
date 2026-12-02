package repository

import (
	"database/sql"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
)

// AtRestStatuses are the only statuses a workflow may be archived in.
var AtRestStatuses = []string{"FINISHED", "FAILED", "ERROR"}

const (
	workflowCols = `id, status, execution_count, retry_count, created, modified, next_activation, started, executor_id, executor_group, workflow_type, external_id, business_key, state, state_vars, parent_workflow_id`
	actionCols   = `id, workflow_id, execution_count, executor_id, retry_count, type, name, text, date_time`
)

// ArchiveRepository moves finished workflows to the archive tables, purges old
// archive rows and trims oversized action histories.
type ArchiveRepository struct {
	db    *sql.DB
	clock core.Clock
}

func NewArchiveRepository(db *sql.DB, clock core.Clock) *ArchiveRepository {
	return &ArchiveRepository{db: db, clock: clock}
}

func atRestList() string {
	q := make([]string, len(AtRestStatuses))
	for i, s := range AtRestStatuses {
		q[i] = "'" + s + "'"
	}
	return strings.Join(q, ", ")
}

func scanIDs(rows *sql.Rows) ([]int64, error) {
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ArchiveBatch moves up to batchSize eligible workflows (and their actions) to the archive.
// Returns workflows moved. The whole batch is one transaction.
func (r *ArchiveRepository) ArchiveBatch(executorGroup string, cutoff time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	cutoffStr := formatDateInDatabase(cutoff)
	atRest := atRestList()

	// 1. pick candidates: at rest, old enough, no live children, parent absent or at rest.
	sel := `SELECT w.id FROM workflow w
		WHERE w.status IN (` + atRest + `)
		  AND ` + dateBeforePlaceholder("w.modified", 1) + `
		  AND w.executor_group = ` + placeholder(2) + `
		  AND NOT EXISTS (SELECT 1 FROM workflow c WHERE c.parent_workflow_id = w.id)
		  AND (w.parent_workflow_id IS NULL OR NOT EXISTS
		       (SELECT 1 FROM workflow p WHERE p.id = w.parent_workflow_id AND p.status NOT IN (` + atRest + `)))
		ORDER BY w.id ASC
		LIMIT ` + placeholder(3)
	rows, err := tx.Query(sel, cutoffStr, executorGroup, batchSize)
	if err != nil {
		return 0, err
	}
	ids, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}

	// 2. copy to the archive, re-applying the predicates that matter for safety.
	in, idArgs := inClause(ids, 1)
	ins := `INSERT INTO workflow_archive (` + workflowCols + `, archived)
		SELECT ` + workflowCols + `, ` + nowFunc(r.clock) + ` FROM workflow
		WHERE id IN (` + in + `) AND status IN (` + atRest + `) AND ` + dateBeforePlaceholder("modified", len(ids)+1)
	if _, err := tx.Exec(ins, append(idArgs, cutoffStr)...); err != nil {
		return 0, err
	}

	// 3. find which ids actually made it into the archive.
	in, idArgs = inClause(ids, 1)
	rows, err = tx.Query(`SELECT id FROM workflow_archive WHERE id IN (`+in+`)`, idArgs...)
	if err != nil {
		return 0, err
	}
	moved, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}
	if len(moved) == 0 {
		return 0, nil
	}

	// 4. move actions, then delete live rows for exactly those ids.
	in, idArgs = inClause(moved, 1)
	if _, err := tx.Exec(`INSERT INTO workflow_actions_archive (`+actionCols+`) SELECT `+actionCols+
		` FROM workflow_actions WHERE workflow_id IN (`+in+`)`, idArgs...); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM workflow_actions WHERE workflow_id IN (`+in+`)`, idArgs...); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM workflow WHERE id IN (`+in+`)`, idArgs...); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(moved), nil
}

// DeleteArchivedBatch deletes up to batchSize archive workflows (and their archived actions) with archived < cutoff.
func (r *ArchiveRepository) DeleteArchivedBatch(executorGroup string, cutoff time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT id FROM workflow_archive WHERE executor_group = `+placeholder(1)+
		` AND `+dateBeforePlaceholder("archived", 2)+` ORDER BY id ASC LIMIT `+placeholder(3),
		executorGroup, formatDateInDatabase(cutoff), batchSize)
	if err != nil {
		return 0, err
	}
	ids, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	in, args := inClause(ids, 1)
	if _, err := tx.Exec(`DELETE FROM workflow_actions_archive WHERE workflow_id IN (`+in+`)`, args...); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM workflow_archive WHERE id IN (`+in+`)`, args...); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// TrimActions deletes the oldest workflow_actions rows (by id) of live workflows in the group that have more
// than maxActions rows, keeping the newest maxActions. Handles at most maxWorkflows workflows per call.
// Returns rows deleted.
func (r *ArchiveRepository) TrimActions(executorGroup string, maxActions int, maxWorkflows int) (int64, error) {
	if maxActions <= 0 || maxWorkflows <= 0 {
		return 0, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT a.workflow_id FROM workflow_actions a
		JOIN workflow w ON w.id = a.workflow_id
		WHERE w.executor_group = `+placeholder(1)+`
		GROUP BY a.workflow_id
		HAVING COUNT(*) > `+placeholder(2)+`
		ORDER BY a.workflow_id ASC
		LIMIT `+placeholder(3), executorGroup, maxActions, maxWorkflows)
	if err != nil {
		return 0, err
	}
	wfIDs, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}

	var total int64
	for _, wfID := range wfIDs {
		// id of the oldest action to keep = the maxActions-th newest.
		var keepFrom int64
		err := tx.QueryRow(`SELECT id FROM workflow_actions WHERE workflow_id = `+placeholder(1)+
			` ORDER BY id DESC LIMIT 1 OFFSET `+placeholder(2), wfID, maxActions-1).Scan(&keepFrom)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		res, err := tx.Exec(`DELETE FROM workflow_actions WHERE workflow_id = `+placeholder(1)+
			` AND id < `+placeholder(2), wfID, keepFrom)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		total += n
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return total, nil
}
