package repository

import (
	"database/sql"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// SaveSignal stores a signal for a workflow and returns its id, then wakes the workflow (WakeIfSignalled).
// A workflow held by an executor is woken when its run ends instead.
func (r *WorkflowRepository) SaveSignal(s *domain.WorkflowSignal) (int64, error) {
	base := `INSERT INTO workflow_signal (workflow_id, name, payload, target_state, created) VALUES (` +
		placeholder(1) + `, ` + placeholder(2) + `, ` + placeholder(3) + `, ` + placeholder(4) + `, ` + nowFunc(r.clock) + `)`
	args := []interface{}{s.WorkflowID, s.Name, nullIfEmpty(s.Payload), nullIfEmpty(s.TargetState)}
	if supportsReturning() {
		if err := r.db.QueryRow(base+" RETURNING id", args...).Scan(&s.ID); err != nil {
			return 0, err
		}
	} else {
		res, err := r.db.Exec(base, args...)
		if err != nil {
			return 0, err
		}
		if s.ID, err = res.LastInsertId(); err != nil {
			return 0, err
		}
	}
	return s.ID, r.WakeIfSignalled(s.WorkflowID)
}

// PendingSignals returns a workflow's undelivered signals, oldest first.
func (r *WorkflowRepository) PendingSignals(workflowID int64) ([]domain.WorkflowSignal, error) {
	rows, err := r.db.Query(`SELECT id, workflow_id, name, payload, target_state FROM workflow_signal WHERE workflow_id = `+
		placeholder(1)+` AND consumed IS NULL ORDER BY id`, workflowID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []domain.WorkflowSignal
	for rows.Next() {
		var s domain.WorkflowSignal
		var payload, state sql.NullString
		if err := rows.Scan(&s.ID, &s.WorkflowID, &s.Name, &payload, &state); err != nil {
			return nil, err
		}
		s.Payload, s.TargetState = payload.String, state.String
		out = append(out, s)
	}
	return out, rows.Err()
}

// ConsumeSignals delivers signals in one transaction: it stores the merged state variables, moves the
// workflow to state when state is not empty (resetting its retry count), and marks the signals consumed.
func (r *WorkflowRepository) ConsumeSignals(workflowID int64, stateVars string, state string, ids []int64) error {
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if state != "" {
		_, err = tx.Exec(`UPDATE workflow SET state_vars = `+placeholder(1)+`, state = `+placeholder(2)+
			`, retry_count = 0, modified = `+nowFunc(r.clock)+` WHERE id = `+placeholder(3), stateVars, state, workflowID)
	} else {
		_, err = tx.Exec(`UPDATE workflow SET state_vars = `+placeholder(1)+`, modified = `+nowFunc(r.clock)+
			` WHERE id = `+placeholder(2), stateVars, workflowID)
	}
	if err != nil {
		return err
	}
	if len(ids) > 0 {
		in, args := inClause(ids, 1)
		if _, err := tx.Exec(`UPDATE workflow_signal SET consumed = `+nowFunc(r.clock)+` WHERE id IN (`+in+`)`, args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// WakeIfSignalled makes a workflow that no executor holds due now when it has undelivered signals. A
// FINISHED or FAILED workflow is reopened (IN_PROGRESS, retry count 0); ERROR is left alone. It runs after
// a signal is stored and at the end of every run, so a signal sent during a run is never left behind.
func (r *WorkflowRepository) WakeIfSignalled(workflowID int64) error {
	// retry_count is set before status: MySQL evaluates SET assignments left to right.
	_, err := r.db.Exec(`UPDATE workflow SET next_activation = `+placeholder(1)+`, modified = `+nowFunc(r.clock)+
		`, retry_count = CASE WHEN status IN ('FINISHED', 'FAILED') THEN 0 ELSE retry_count END`+
		`, status = CASE WHEN status IN ('FINISHED', 'FAILED') THEN 'IN_PROGRESS' ELSE status END`+
		` WHERE id = `+placeholder(2)+` AND executor_id IS NULL AND status IN ('NEW', 'IN_PROGRESS', 'FINISHED', 'FAILED')`+
		` AND EXISTS (SELECT 1 FROM workflow_signal WHERE workflow_id = `+placeholder(3)+` AND consumed IS NULL)`,
		formatDateInDatabase(r.clock.Now()), workflowID, workflowID)
	return err
}

func nullIfEmpty(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
