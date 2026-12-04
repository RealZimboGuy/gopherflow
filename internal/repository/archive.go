package repository

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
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

// maxBatch caps batch sizes so IN lists stay under SQLite's bind-parameter limit.
const maxBatch = 500

func clampBatch(n int) int {
	if n > maxBatch {
		return maxBatch
	}
	return n
}

// ArchiveBatch moves up to batchSize eligible workflows (and their actions) to the archive.
// Returns workflows moved. The move is one transaction.
func (r *ArchiveRepository) ArchiveBatch(executorGroup string, cutoff time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, nil
	}
	batchSize = clampBatch(batchSize)
	atRest := atRestList()

	// pick candidates: at rest, old enough, no live children, parent absent or at rest.
	sel := `SELECT w.id FROM workflow w
		WHERE w.status IN (` + atRest + `)
		  AND ` + dateBeforePlaceholder("w.modified", 1) + `
		  AND w.executor_group = ` + placeholder(2) + `
		  AND NOT EXISTS (SELECT 1 FROM workflow c WHERE c.parent_workflow_id = w.id)
		  AND (w.parent_workflow_id IS NULL OR NOT EXISTS
		       (SELECT 1 FROM workflow p WHERE p.id = w.parent_workflow_id AND p.status NOT IN (` + atRest + `)))
		ORDER BY w.id ASC
		LIMIT ` + placeholder(3)
	rows, err := r.db.Query(sel, formatDateInDatabase(cutoff), executorGroup, batchSize)
	if err != nil {
		return 0, err
	}
	ids, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}
	return r.moveToArchive(ids, cutoff)
}

// moveToArchive moves the given workflows and their actions to the archive in one transaction.
// Rows are first claimed with a row-locking no-op update that re-applies the status and cutoff
// predicates, so a workflow revived since the ids were selected stays live. Returns workflows moved.
func (r *ArchiveRepository) moveToArchive(ids []int64, cutoff time.Time) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit; on an error path the original error is what matters

	cutoffStr := formatDateInDatabase(cutoff)
	atRest := atRestList()
	predicate := func(n int) string {
		return ` AND status IN (` + atRest + `) AND ` + dateBeforePlaceholder("modified", n)
	}

	// 1. claim (lock) the candidates that still qualify.
	in, idArgs := inClause(ids, 1)
	if _, err := tx.Exec(`UPDATE workflow SET status = status WHERE id IN (`+in+`)`+predicate(len(ids)+1),
		append(idArgs, cutoffStr)...); err != nil {
		return 0, err
	}

	// 2. which of them still qualify (RowsAffected is unreliable for no-op updates on MySQL).
	in, idArgs = inClause(ids, 1)
	rows, err := tx.Query(`SELECT id FROM workflow WHERE id IN (`+in+`)`+predicate(len(ids)+1)+` ORDER BY id`,
		append(idArgs, cutoffStr)...)
	if err != nil {
		return 0, err
	}
	confirmed, err := scanIDs(rows)
	if err != nil {
		return 0, err
	}
	if len(confirmed) == 0 {
		return 0, nil
	}

	// 3. copy, then delete, for exactly the confirmed ids.
	in, idArgs = inClause(confirmed, 1)
	if _, err := tx.Exec(`INSERT INTO workflow_archive (`+workflowCols+`, archived)
		SELECT `+workflowCols+`, `+nowFunc(r.clock)+` FROM workflow WHERE id IN (`+in+`)`, idArgs...); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO workflow_actions_archive (`+actionCols+`) SELECT `+actionCols+
		` FROM workflow_actions WHERE workflow_id IN (`+in+`)`, idArgs...); err != nil {
		return 0, err
	}
	// Delete only the actions that were copied: an action committed after the copy stays, so the
	// workflow delete below fails on the foreign key and the batch rolls back instead of losing it.
	in2, idArgs2 := inClause(confirmed, len(confirmed)+1)
	if _, err := tx.Exec(`DELETE FROM workflow_actions WHERE workflow_id IN (`+in+`)`+
		` AND id IN (SELECT id FROM workflow_actions_archive WHERE workflow_id IN (`+in2+`))`,
		append(append([]interface{}{}, idArgs...), idArgs2...)...); err != nil {
		return 0, err
	}
	// Signals of an ended workflow are never delivered; the delivered ones are in the action history.
	if _, err := tx.Exec(`DELETE FROM workflow_signal WHERE workflow_id IN (`+in+`)`, idArgs...); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM workflow WHERE id IN (`+in+`)`+predicate(len(confirmed)+1),
		append(idArgs, cutoffStr)...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if int(n) != len(confirmed) {
		return 0, fmt.Errorf("archive: deleted %d workflows, expected %d", n, len(confirmed))
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(confirmed), nil
}

// DeleteArchivedBatch deletes up to batchSize archive workflows (and their archived actions) with archived < cutoff.
func (r *ArchiveRepository) DeleteArchivedBatch(executorGroup string, cutoff time.Time, batchSize int) (int, error) {
	if batchSize <= 0 {
		return 0, nil
	}
	batchSize = clampBatch(batchSize)

	// Select before opening the transaction: a transaction that reads and then writes can fail
	// immediately with "database is locked" on SQLite when another writer gets in between.
	rows, err := r.db.Query(`SELECT id FROM workflow_archive WHERE executor_group = `+placeholder(1)+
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
	tx, err := r.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit; on an error path the original error is what matters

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
	rows, err := r.db.Query(`SELECT a.workflow_id FROM workflow_actions a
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
		n, err := r.trimWorkflow(wfID, maxActions)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// trimWorkflow keeps the newest maxActions actions of one workflow. The id lookup runs outside any
// transaction (see DeleteArchivedBatch); the delete is a single statement and so atomic by itself.
func (r *ArchiveRepository) trimWorkflow(wfID int64, maxActions int) (int64, error) {
	// id of the oldest action to keep = the maxActions-th newest.
	var keepFrom int64
	err := r.db.QueryRow(`SELECT id FROM workflow_actions WHERE workflow_id = `+placeholder(1)+
		` ORDER BY id DESC LIMIT 1 OFFSET `+placeholder(2), wfID, maxActions-1).Scan(&keepFrom)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	res, err := r.db.Exec(`DELETE FROM workflow_actions WHERE workflow_id = `+placeholder(1)+
		` AND id < `+placeholder(2), wfID, keepFrom)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ErrNotArchived is returned by Restore when the workflow is not in the archive.
var ErrNotArchived = errors.New("workflow is not in the archive")

// ExternalIDInUseError is returned by Restore when a workflow being restored has the same external id
// as a row in the live workflow table (any type, any status: the live table treats external ids as unique).
type ExternalIDInUseError struct {
	ExternalID string
	WorkflowID int64
}

func (e *ExternalIDInUseError) Error() string {
	return fmt.Sprintf("external id %q is in use by live workflow %d", e.ExternalID, e.WorkflowID)
}

type queryer interface {
	QueryRow(query string, args ...interface{}) *sql.Row
}

const archivedWorkflowCols = workflowCols + `, archived`

type rowScanner interface {
	Scan(dest ...interface{}) error
}

func scanArchivedWorkflow(s rowScanner) (domain.Workflow, error) {
	var wf domain.Workflow
	err := s.Scan(&wf.ID, &wf.Status, &wf.ExecutionCount, &wf.RetryCount, &wf.Created, &wf.Modified,
		&wf.NextActivation, &wf.Started, &wf.ExecutorID, &wf.ExecutorGroup, &wf.WorkflowType, &wf.ExternalID,
		&wf.BusinessKey, &wf.State, &wf.StateVars, &wf.ParentWorkflowID, &wf.Archived)
	return wf, err
}

// FindArchivedByID returns an archived workflow; sql.ErrNoRows when absent.
func (r *ArchiveRepository) FindArchivedByID(id int64) (*domain.Workflow, error) {
	wf, err := scanArchivedWorkflow(r.db.QueryRow(
		`SELECT `+archivedWorkflowCols+` FROM workflow_archive WHERE id = `+placeholder(1), id))
	if err != nil {
		return nil, err
	}
	return &wf, nil
}

// FindArchivedByExternalID returns the most recently created archived workflow with this external id;
// sql.ErrNoRows when there is none. Unlike live workflows, archived ones may share an external id.
func (r *ArchiveRepository) FindArchivedByExternalID(externalID string) (*domain.Workflow, error) {
	wf, err := scanArchivedWorkflow(r.db.QueryRow(
		`SELECT `+archivedWorkflowCols+` FROM workflow_archive WHERE external_id = `+placeholder(1)+` ORDER BY id DESC LIMIT 1`, externalID))
	if err != nil {
		return nil, err
	}
	return &wf, nil
}

// FindArchivedActions returns the archived actions of a workflow, newest first (as the live query does).
func (r *ArchiveRepository) FindArchivedActions(workflowID int64) (*[]domain.WorkflowAction, error) {
	rows, err := r.db.Query(`SELECT id, workflow_id, executor_id, execution_count, retry_count, type, name, text, date_time
		FROM workflow_actions_archive WHERE workflow_id = `+placeholder(1)+` ORDER BY id DESC`, workflowID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	actions := []domain.WorkflowAction{}
	for rows.Next() {
		var a domain.WorkflowAction
		var executorID sql.NullInt64
		if err := rows.Scan(&a.ID, &a.WorkflowID, &executorID, &a.ExecutionCount, &a.RetryCount,
			&a.Type, &a.Name, &a.Text, &a.DateTime); err != nil {
			return nil, err
		}
		a.ExecutorID = executorID.Int64
		actions = append(actions, a)
	}
	return &actions, rows.Err()
}

// FindArchivedChildren returns the archived workflows whose parent is parentID.
func (r *ArchiveRepository) FindArchivedChildren(parentID int64) (*[]domain.Workflow, error) {
	rows, err := r.db.Query(`SELECT `+archivedWorkflowCols+` FROM workflow_archive WHERE parent_workflow_id = `+
		placeholder(1)+` ORDER BY id ASC`, parentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	children := []domain.Workflow{}
	for rows.Next() {
		wf, err := scanArchivedWorkflow(rows)
		if err != nil {
			return nil, err
		}
		children = append(children, wf)
	}
	return &children, rows.Err()
}

func lowestLiveID(q queryer, workflowType, externalID string) (int64, bool, error) {
	var id int64
	err := q.QueryRow(`SELECT id FROM workflow WHERE workflow_type = `+placeholder(1)+
		` AND external_id = `+placeholder(2)+` AND status NOT IN (`+atRestList()+`) ORDER BY id ASC LIMIT 1`,
		workflowType, externalID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// anyLiveIDWithExternalID returns the smallest id of any live row with this external id, whatever its
// type or status.
func anyLiveIDWithExternalID(q queryer, externalID string) (int64, bool, error) {
	var id int64
	err := q.QueryRow(`SELECT id FROM workflow WHERE external_id = `+placeholder(1)+` ORDER BY id ASC LIMIT 1`,
		externalID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// LowestLiveID returns the smallest id of a not-at-rest workflow with this type and external id.
func (r *ArchiveRepository) LowestLiveID(workflowType, externalID string) (id int64, found bool, err error) {
	return lowestLiveID(r.db, workflowType, externalID)
}

// ReleaseAtRestExternalID frees an external id held by a workflow of this type that is at rest, by renaming
// its external id to <external id>#ended-<id>. A new live workflow can then take the id. Live holders and
// holders of another type are left alone. It returns how many rows were renamed.
func (r *ArchiveRepository) ReleaseAtRestExternalID(workflowType, externalID string) (int64, error) {
	var id int64
	err := r.db.QueryRow(`SELECT id FROM workflow WHERE workflow_type = `+placeholder(1)+
		` AND external_id = `+placeholder(2)+` AND status IN (`+atRestList()+`)`, workflowType, externalID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	res, err := r.db.Exec(`UPDATE workflow SET external_id = `+placeholder(1)+` WHERE id = `+placeholder(2)+
		` AND external_id = `+placeholder(3), fmt.Sprintf("%s#ended-%d", externalID, id), id, externalID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Restore moves the workflow, any archived ancestors, and their actions back to the live tables in one
// transaction, sets modified = now on each restored workflow, and adds a RESTORED action to the
// requested workflow. Returns ErrNotArchived or *ExternalIDInUseError when it cannot proceed.
func (r *ArchiveRepository) Restore(id int64, username string) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit; on an error path the original error is what matters

	// 1. claim (lock) the requested row and each archived ancestor, collecting ancestors-first order.
	var chain []domain.Workflow // requested first, then its ancestors
	var missingParent int64     // parent of the topmost restored workflow when it exists nowhere
	cur := id
	for {
		if _, err := tx.Exec(`UPDATE workflow_archive SET archived = archived WHERE id = `+placeholder(1), cur); err != nil {
			return err
		}
		wf, err := scanArchivedWorkflow(tx.QueryRow(
			`SELECT `+archivedWorkflowCols+` FROM workflow_archive WHERE id = `+placeholder(1), cur))
		if err == sql.ErrNoRows {
			if len(chain) == 0 {
				return ErrNotArchived
			}
			// the parent is not archived: leave it if live, otherwise it is gone and the link is dropped.
			var one int64
			err := tx.QueryRow(`SELECT id FROM workflow WHERE id = `+placeholder(1), cur).Scan(&one)
			if err == sql.ErrNoRows {
				missingParent = cur
			} else if err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}
		chain = append(chain, wf)
		if !wf.ParentWorkflowID.Valid {
			break
		}
		cur = wf.ParentWorkflowID.Int64
	}

	// 2. refuse if any restored external id is held by any row in the live workflow table.
	for _, wf := range chain {
		if wf.ExternalID == "" {
			continue
		}
		liveID, found, err := anyLiveIDWithExternalID(tx, wf.ExternalID)
		if err != nil {
			return err
		}
		if found {
			return &ExternalIDInUseError{ExternalID: wf.ExternalID, WorkflowID: liveID}
		}
	}

	// 3. copy ancestors before descendants (self-referencing foreign key), one workflow per statement.
	// strings.Replace relies on "modified" (and "parent_workflow_id") appearing exactly once in workflowCols.
	selectCols := strings.Replace(workflowCols, "modified", nowFunc(r.clock), 1)
	orphanCols := strings.Replace(selectCols, "parent_workflow_id", "NULL", 1)
	ids := make([]int64, len(chain))
	for i := range chain {
		wf := chain[len(chain)-1-i]
		ids[i] = wf.ID
		cols := selectCols
		if missingParent != 0 && i == 0 {
			cols = orphanCols // topmost restored workflow: its parent no longer exists
		}
		if _, err := tx.Exec(`INSERT INTO workflow (`+workflowCols+`) SELECT `+cols+
			` FROM workflow_archive WHERE id = `+placeholder(1), wf.ID); err != nil {
			return err
		}
	}
	in, idArgs := inClause(ids, 1)
	if _, err := tx.Exec(`INSERT INTO workflow_actions (`+actionCols+`) SELECT `+actionCols+
		` FROM workflow_actions_archive WHERE workflow_id IN (`+in+`)`, idArgs...); err != nil {
		return err
	}

	// 4. remove from the archive.
	if _, err := tx.Exec(`DELETE FROM workflow_actions_archive WHERE workflow_id IN (`+in+`)`, idArgs...); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM workflow_archive WHERE id IN (`+in+`)`, idArgs...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if int(n) != len(ids) {
		return fmt.Errorf("restore: removed %d archive rows, expected %d", n, len(ids))
	}

	// 5. audit trail on the requested workflow.
	text := "Restored from archive by " + username
	if missingParent != 0 {
		text += fmt.Sprintf("; parent workflow %d no longer exists", missingParent)
	}
	if _, err := tx.Exec(`INSERT INTO workflow_actions (workflow_id, executor_id, execution_count, retry_count, type, name, text, date_time)
		VALUES (`+placeholder(1)+`, 0, 0, 0, 'RESTORED', `+placeholder(2)+`, `+placeholder(3)+`, `+placeholder(4)+`)`,
		id, chain[0].State, text, r.clock.Now()); err != nil {
		return err
	}
	return tx.Commit()
}
