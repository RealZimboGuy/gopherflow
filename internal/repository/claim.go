package repository

import (
	"database/sql"
	"strconv"
	"strings"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// usesSkipLocked reports whether the database claims rows with SELECT ... FOR UPDATE SKIP LOCKED
// (Postgres and MySQL 8). SQLite has a single writer and claims row by row instead.
func usesSkipLocked() bool {
	db := config.GetSystemSettingString(config.DATABASE_TYPE)
	return db == config.DATABASE_TYPE_POSTGRES || db == config.DATABASE_TYPE_MYSQL
}

// claimSelectQuery selects due, unclaimed workflows of the group whose type is one of nTypes types. Bind
// order: executor group, the types, the limit.
func claimSelectQuery(nTypes int, clock core.Clock) string {
	in := make([]string, nTypes)
	for i := range in {
		in[i] = placeholder(i + 2)
	}
	q := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow
		WHERE ` + dateBeforeNow("next_activation", clock) + `
		  AND status IN ('NEW', 'IN_PROGRESS')
		  AND executor_id IS NULL
		  AND executor_group = ` + placeholder(1) + `
		  AND workflow_type IN (` + strings.Join(in, ", ") + `)
		ORDER BY next_activation ASC
		LIMIT ` + placeholder(nTypes+2)
	if usesSkipLocked() {
		q += `
		FOR UPDATE SKIP LOCKED`
	}
	return q
}

// ClaimPendingWorkflows claims up to limit due workflows of executorGroup whose type is in types for
// executorID: each comes back SCHEDULED and carrying executorID. beforeClaim, when set, is called with the
// ids about to be claimed before the claim is written, so the caller can track them first; an id passed to
// it that is not in the result was lost to another node.
//
// On Postgres and MySQL the rows are selected FOR UPDATE SKIP LOCKED and claimed in one transaction, so
// nodes polling together take different rows instead of racing for the same ones. On SQLite each row is
// claimed with a conditional update, as before.
func (r *WorkflowRepository) ClaimPendingWorkflows(executorID int64, executorGroup string, types []string, limit int, beforeClaim func(ids []int64)) (*[]domain.Workflow, error) {
	claimed := []domain.Workflow{}
	if len(types) == 0 || limit <= 0 {
		return &claimed, nil
	}
	args := make([]interface{}, 0, len(types)+2)
	args = append(args, executorGroup)
	for _, t := range types {
		args = append(args, t)
	}
	args = append(args, limit)
	query := claimSelectQuery(len(types), r.clock)

	if !usesSkipLocked() {
		rows, err := r.db.Query(query, args...)
		if err != nil {
			return nil, err
		}
		candidates, err := scanWorkflowRows(rows)
		if err != nil {
			return nil, err
		}
		for _, wf := range candidates {
			if beforeClaim != nil {
				beforeClaim([]int64{wf.ID})
			}
			if r.MarkWorkflowAsScheduledForExecution(wf.ID, executorID, wf.Modified) {
				markClaimed(&wf, executorID)
				claimed = append(claimed, wf)
			}
		}
		return &claimed, nil
	}

	tx, err := r.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	candidates, err := scanWorkflowRows(rows)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return &claimed, tx.Commit()
	}
	ids := make([]int64, len(candidates))
	in := make([]string, len(candidates))
	updArgs := []interface{}{executorID}
	for i, wf := range candidates {
		ids[i] = wf.ID
		in[i] = placeholder(i + 2)
		updArgs = append(updArgs, wf.ID)
	}
	if beforeClaim != nil {
		beforeClaim(ids)
	}
	if _, err := tx.Exec(`UPDATE workflow SET status = 'SCHEDULED', modified = `+nowFunc(r.clock)+`, executor_id = `+placeholder(1)+
		` WHERE id IN (`+strings.Join(in, ", ")+`)`, updArgs...); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for _, wf := range candidates {
		markClaimed(&wf, executorID)
		claimed = append(claimed, wf)
	}
	return &claimed, nil
}

func markClaimed(wf *domain.Workflow, executorID int64) {
	wf.Status = "SCHEDULED"
	wf.ExecutorID = sql.NullString{String: strconv.FormatInt(executorID, 10), Valid: true}
}

// scanWorkflowRows reads ALL_COLUMNS rows and closes rows.
func scanWorkflowRows(rows *sql.Rows) ([]domain.Workflow, error) {
	defer rows.Close()
	var out []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		if err := rows.Scan(&wf.ID, &wf.Status, &wf.ExecutionCount, &wf.RetryCount, &wf.Created, &wf.Modified,
			&wf.NextActivation, &wf.Started, &wf.ExecutorID, &wf.ExecutorGroup, &wf.WorkflowType, &wf.ExternalID,
			&wf.BusinessKey, &wf.State, &wf.StateVars, &wf.ParentWorkflowID); err != nil {
			return nil, err
		}
		out = append(out, wf)
	}
	return out, rows.Err()
}
