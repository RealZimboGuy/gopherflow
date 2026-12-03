package repository

import (
	"database/sql"
	"fmt"

	"github.com/RealZimboGuy/gopherflow/internal/config"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	domain "github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/models"

	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type WorkflowRepository struct {
	db    *sql.DB
	clock core.Clock
}

// WorkflowOverviewRow holds grouped counts by executor_group and workflow_type
type WorkflowOverviewRow struct {
	ExecutorGroup   string
	WorkflowType    string
	NewCount        int
	ScheduledCount  int
	ExecutingCount  int
	FinishedCount   int
	InProgressCount int
}

// DefinitionStateRow holds counts by state for a workflow type
type DefinitionStateRow struct {
	State           string
	NewCount        int
	ScheduledCount  int
	ExecutingCount  int
	InProgressCount int
	FinishedCount   int
}

const ALL_COLUMNS = ` id, status, execution_count, retry_count, created, modified,
		       next_activation, started, executor_id, executor_group,
		       workflow_type, external_id, business_key, state, state_vars, parent_workflow_id `

func NewWorkflowRepository(db *sql.DB, clock core.Clock) *WorkflowRepository {
	return &WorkflowRepository{db: db, clock: clock}
}

// WakeParentWorkflow sets a parent workflow's next_activation to now
func (r *WorkflowRepository) WakeParentWorkflow(parentID int64) error {
	now := r.clock.Now()
	query := `
		UPDATE workflow 
		SET next_activation = ` + placeholder(1) + ` 
		WHERE id = ` + placeholder(2) + ` 
		AND status IN ('IN_PROGRESS')
	`

	_, err := r.db.Exec(query, formatDateInDatabase(now), parentID)
	if err != nil {
		return fmt.Errorf("failed to wake parent workflow: %w", err)
	}

	return nil
}

// GetChildrenByParentID retrieves all child workflows for a given parent ID
func (r *WorkflowRepository) GetChildrenByParentID(parentID int64, onlyActive bool) (*[]domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow 
		WHERE parent_workflow_id = ` + placeholder(1)

	// Add filter for active workflows if requested
	if onlyActive {
		query += ` AND status IN ('NEW', 'IN_PROGRESS')`
	}

	rows, err := r.db.Query(query, parentID)
	if err != nil {
		return nil, fmt.Errorf("failed to get child workflows: %w", err)
	}
	defer rows.Close()

	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		err := rows.Scan(
			&wf.ID,
			&wf.Status,
			&wf.ExecutionCount,
			&wf.RetryCount,
			&wf.Created,
			&wf.Modified,
			&wf.NextActivation,
			&wf.Started,
			&wf.ExecutorID,
			&wf.ExecutorGroup,
			&wf.WorkflowType,
			&wf.ExternalID,
			&wf.BusinessKey,
			&wf.State,
			&wf.StateVars,
			&wf.ParentWorkflowID,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan child workflow: %w", err)
		}
		workflows = append(workflows, wf)
	}

	return &workflows, nil
}

func (r *WorkflowRepository) FindByID(id int64) (*domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow WHERE id = ` + placeholder(1) + `
	`

	var wf domain.Workflow
	err := r.db.QueryRow(query, id).Scan(
		&wf.ID,
		&wf.Status,
		&wf.ExecutionCount,
		&wf.RetryCount,
		&wf.Created,
		&wf.Modified,
		&wf.NextActivation,
		&wf.Started,
		&wf.ExecutorID,
		&wf.ExecutorGroup,
		&wf.WorkflowType,
		&wf.ExternalID,
		&wf.BusinessKey,
		&wf.State,
		&wf.StateVars,
		&wf.ParentWorkflowID,
	)

	if err != nil {
		return nil, err
	}
	return &wf, nil
}

func (r *WorkflowRepository) Save(wf *domain.Workflow) (int64, error) {
	// Build dialect-aware placeholders
	vals := []interface{}{wf.Status, wf.ExecutionCount, wf.RetryCount, formatDateInDatabase(wf.Created), formatDateInDatabase(wf.Modified), formatDateInDatabaseNull(wf.NextActivation), formatDateInDatabaseNull(wf.Started), wf.ExecutorID, wf.ExecutorGroup, wf.WorkflowType, wf.ExternalID, wf.BusinessKey, wf.State,
		wf.StateVars, wf.ParentWorkflowID}
	pps := make([]string, 0, len(vals))
	for i := range vals {
		pps = append(pps, placeholder(i+1))
	}
	base := `INSERT INTO workflow (
		status, execution_count, retry_count, created, modified,
		next_activation, started, executor_id, executor_group,
		workflow_type, external_id, business_key, state, state_vars,
		parent_workflow_id
	) VALUES (` + strings.Join(pps, ", ") + `)`
	var err error
	if supportsReturning() {
		query := base + " RETURNING id"
		err = r.db.QueryRow(query, vals...).Scan(&wf.ID)
	} else {
		res, e := r.db.Exec(base, vals...)
		if e != nil {
			err = e
		} else {
			id, e2 := res.LastInsertId()
			if e2 != nil {
				err = e2
			} else {
				wf.ID = id
			}
		}
	}
	return wf.ID, err
}

func formatDateInDatabase(created time.Time) string {
	if config.GetSystemSettingString(config.DATABASE_TYPE) == config.DATABASE_TYPE_SQLLITE {
		return created.UTC().Format("2006-01-02 15:04:05.000")
	}
	if config.GetSystemSettingString(config.DATABASE_TYPE) == config.DATABASE_TYPE_MYSQL {
		return created.UTC().Format("2006-01-02 15:04:05.000000")
	}
	// PostgreSQL supports RFC3339
	return created.UTC().Format(time.RFC3339Nano)

}
func formatDateInDatabaseNull(created sql.NullTime) interface{} {
	if !created.Valid {
		return nil
	}

	if config.GetSystemSettingString(config.DATABASE_TYPE) == config.DATABASE_TYPE_SQLLITE {
		// Format as string for SQLite
		return created.Time.UTC().Format("2006-01-02 15:04:05.000")
	}

	// MySQL also needs string format (without T and Z)
	if config.GetSystemSettingString(config.DATABASE_TYPE) == config.DATABASE_TYPE_MYSQL {
		return created.Time.UTC().Format("2006-01-02 15:04:05.000000")
	}

	// Return time.Time directly for PostgreSQL
	return created.Time

}

func (r *WorkflowRepository) FindPendingWorkflows(size int, executorGroup string) (*[]domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow
		WHERE  ` + dateBeforeNow("next_activation", r.clock) + `
		  AND status in ('NEW', 'IN_PROGRESS')
		  AND executor_id IS NULL
		  AND executor_group = ` + placeholder(1) + `
		ORDER BY next_activation ASC
		LIMIT ` + placeholder(2) + `
	`

	rows, err := r.db.Query(query, executorGroup, size)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		err := rows.Scan(
			&wf.ID,
			&wf.Status,
			&wf.ExecutionCount,
			&wf.RetryCount,
			&wf.Created,
			&wf.Modified,
			&wf.NextActivation,
			&wf.Started,
			&wf.ExecutorID,
			&wf.ExecutorGroup,
			&wf.WorkflowType,
			&wf.ExternalID,
			&wf.BusinessKey,
			&wf.State,
			&wf.StateVars,
			&wf.ParentWorkflowID,
		)
		if err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}

	return &workflows, nil
}

func (r *WorkflowRepository) MarkWorkflowAsScheduledForExecution(id int64, executorId int64, modified time.Time) bool {

	query := `
		UPDATE workflow
		SET status = 'SCHEDULED', modified = ` + nowFunc(r.clock) + `, executor_id = ` + placeholder(1) + `
		WHERE id = ` + placeholder(2) + ` AND modified = ` + placeholder(3) + ` AND status IN ('NEW', 'IN_PROGRESS') AND executor_id IS NULL
	`
	stringdate := formatDateInDatabase(modified)
	result, err := r.db.Exec(query, executorId, id, stringdate)
	if err != nil {
		slog.Error("Failed to mark workflow as scheduled", "error", err, "id", id, "executorId", executorId, "modified", modified)
		return false
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false
	}
	return rowsAffected == 1
}

func (r *WorkflowRepository) UpdateState(id int64, state string) error {

	query := `
		UPDATE workflow
		SET state = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `, retry_count = 0
		WHERE id = ` + placeholder(2) + `
	`
	_, err := r.db.Exec(query, state, id)
	return err
}

func (r *WorkflowRepository) UpdateWorkflowStatus(id int64, status string) error {
	query := `
		UPDATE workflow
		SET status = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(2) + `
	`
	_, err := r.db.Exec(query, status, id)
	return err
}
func (r *WorkflowRepository) UpdateWorkflowStartingTime(id int64) error {
	query := `
		UPDATE workflow
		SET  started = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(1) + `
	`
	_, err := r.db.Exec(query, id)
	return err
}

func (r *WorkflowRepository) SaveWorkflowVariables(id int64, vars string) error {
	query := `
		UPDATE workflow
		SET state_vars = ` + placeholder(1) + `
		WHERE id = ` + placeholder(2) + `
	`
	_, err := r.db.Exec(query, vars, id)
	return err
}

// SaveWorkflowVariablesAndTouch updates state_vars and touches modified timestamp.
func (r *WorkflowRepository) SaveWorkflowVariablesAndTouch(id int64, vars string) error {
	query := `
		UPDATE workflow
		SET state_vars = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(2) + `
	`
	_, err := r.db.Exec(query, vars, id)
	return err
}

func (r *WorkflowRepository) UpdateNextActivationSpecific(id int64, next time.Time) error {
	query := `
		UPDATE workflow
		SET status = 'IN_PROGRESS', next_activation = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(2) + `
	`
	_, err := r.db.Exec(query, formatDateInDatabase(next), id)
	return err
}
func (r *WorkflowRepository) UpdateNextActivationOffset(id int64, offset string) error {
	//if supportsReturning() {
	//	query := `
	//		UPDATE workflow
	//		SET status = 'IN_PROGRESS', next_activation = NOW() + ` + placeholder(1) + `::interval,
	//		    modified = ` + nowFunc(r.clock) + `
	//		WHERE id = ` + placeholder(2) + `
	//	`
	//	_, err := r.db.Exec(query, offset, id)
	//	return err
	//}
	dur, err := ParsePostgresInterval(offset)
	if err != nil {
		return err
	}
	next := time.Now().UTC().Add(dur)
	query := `
		UPDATE workflow
		SET status = 'IN_PROGRESS', next_activation = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(2) + `
	`
	_, err = r.db.Exec(query, formatDateInDatabase(next), id)
	return err
}

// intervalPart matches one number and unit, such as "2 days", "5 mins" or "30s". Longer unit names come
// first in each group so "ms" is not read as "m", and there is no word boundary after the unit so Go
// durations such as "1h30m" read part by part.
var intervalPart = regexp.MustCompile(`(?i)^\s*(-?\d+(?:\.\d*)?)\s*(weeks|week|w|days|day|d|hours|hour|hrs|hr|h|milliseconds|millisecond|msecs|msec|ms|minutes|minute|mins|min|m|seconds|second|secs|sec|s)`)

// intervalSeparator matches what may stand between two parts: a comma or "and".
var intervalSeparator = regexp.MustCompile(`(?i)^\s*(,|and\s)\s*`)

// bareMinutes matches a plain number, which has always meant minutes.
var bareMinutes = regexp.MustCompile(`^\s*(-?\d+)\s*$`)

// ParsePostgresInterval converts an interval such as "1 day 2 hours", "1 hour, 30 mins", "1h30m",
// "30 seconds" or "5" (minutes) to a time.Duration. Units are weeks, days, hours (hr, hrs), minutes
// (min, mins), seconds (sec, secs) and milliseconds (ms, msec), in long or short form; parts may be
// separated by spaces, a comma or "and". Any text it does not understand is an error, so a typo never schedules the wrong time.
func ParsePostgresInterval(interval string) (time.Duration, error) {
	interval = strings.TrimSpace(interval)
	if interval == "" {
		return 0, nil
	}
	if m := bareMinutes.FindStringSubmatch(interval); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			return 0, fmt.Errorf("invalid interval %q: %w", interval, err)
		}
		return time.Duration(n) * time.Minute, nil
	}

	var total time.Duration
	rest := interval
	for strings.TrimSpace(rest) != "" {
		m := intervalPart.FindStringSubmatchIndex(rest)
		if m == nil {
			return 0, fmt.Errorf("invalid interval %q: cannot read %q (units: weeks, days, hours, minutes, seconds, ms)", interval, strings.TrimSpace(rest))
		}
		value, err := strconv.ParseFloat(rest[m[2]:m[3]], 64)
		if err != nil {
			return 0, fmt.Errorf("invalid number in interval %q: %w", interval, err)
		}
		var unit time.Duration
		switch strings.ToLower(rest[m[4]:m[5]]) {
		case "week", "weeks", "w":
			unit = 7 * 24 * time.Hour
		case "day", "days", "d":
			unit = 24 * time.Hour
		case "hour", "hours", "hr", "hrs", "h":
			unit = time.Hour
		case "minute", "minutes", "min", "mins", "m":
			unit = time.Minute
		case "second", "seconds", "sec", "secs", "s":
			unit = time.Second
		default: // ms, msec, msecs, millisecond, milliseconds
			unit = time.Millisecond
		}
		total += time.Duration(value * float64(unit))
		rest = rest[m[1]:]
		if sep := intervalSeparator.FindStringIndex(rest); sep != nil && strings.TrimSpace(rest[sep[1]:]) != "" {
			rest = rest[sep[1]:]
		}
	}
	return total, nil
}

func (r *WorkflowRepository) ClearExecutorId(id int64) error {
	query := `
		UPDATE workflow
		SET executor_id = NULL, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(1) + `
	`
	_, err := r.db.Exec(query, id)
	return err
}

func (r *WorkflowRepository) IncrementRetryCounterAndSetNextActivation(id int64, activation time.Time) error {
	query := `
		UPDATE workflow
		SET status = 'IN_PROGRESS', executor_id = NULL, retry_count = retry_count + 1, next_activation = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(2) + `
	`
	_, err := r.db.Exec(query, formatDateInDatabase(activation), id)
	return err
}

func (r *WorkflowRepository) FindByExternalId(id string) (*domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow WHERE external_id = ` + placeholder(1) + `
	`
	var wf domain.Workflow
	err := r.db.QueryRow(query, id).Scan(
		&wf.ID,
		&wf.Status,
		&wf.ExecutionCount,
		&wf.RetryCount,
		&wf.Created,
		&wf.Modified,
		&wf.NextActivation,
		&wf.Started,
		&wf.ExecutorID,
		&wf.ExecutorGroup,
		&wf.WorkflowType,
		&wf.ExternalID,
		&wf.BusinessKey,
		&wf.State,
		&wf.StateVars,
		&wf.ParentWorkflowID,
	)
	if err != nil {
		return nil, err
	}
	return &wf, nil
}

func (r *WorkflowRepository) FindStuckWorkflows(minutesRepair string, executorGroup string, limit int) (*[]domain.Workflow, error) {
	//if supportsReturning() { // Postgres flavor using interval
	//	query = `
	//	SELECT ` + ALL_COLUMNS + `
	//	FROM workflow
	//	WHERE modified < NOW() - (` + placeholder(1) + ` || ' minutes')::interval
	//	  AND status IN ('SCHEDULED', 'EXECUTING', 'IN_PROGRESS', 'LOCK')
	//	  AND executor_group = ` + placeholder(2) + `
	//	  AND executor_id NOT IN (
	//	      SELECT id
	//	      FROM executors
	//	      WHERE last_active > NOW() - (` + placeholder(1) + ` || ' minutes')::interval
	//	  )
	//	ORDER BY next_activation ASC
	//	LIMIT ` + placeholder(3) + `
	//	`
	//} else {
	// Generic flavor without interval math: compare against parameterized cutoff times
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow
		WHERE modified < ` + placeholder(1) + `
		  AND status IN ('SCHEDULED', 'EXECUTING', 'IN_PROGRESS', 'LOCK')
		  AND executor_group = ` + placeholder(2) + `
		  AND executor_id NOT IN (
		      SELECT id
		      FROM executors
		      WHERE last_active > ` + placeholder(3) + `
		  )
		ORDER BY next_activation ASC
		LIMIT ` + placeholder(4) + `
		`
	// For non-Postgres, we will shift args: compute cutoffs in Go: now - minutesRepair minutes
	//}
	//if supportsReturning() {
	//	rows, err := r.db.Query(query, minutesRepair, executorGroup, limit)
	//	if err != nil {
	//		return nil, err
	//	}
	//	defer rows.Close()
	//	var workflows []domain.Workflow
	//	for rows.Next() {
	//		var wf domain.Workflow
	//		err := rows.Scan(
	//			&wf.ID,
	//			&wf.Status,
	//			&wf.ExecutionCount,
	//			&wf.RetryCount,
	//			&wf.Created,
	//			&wf.Modified,
	//			&wf.NextActivation,
	//			&wf.Started,
	//			&wf.ExecutorID,
	//			&wf.ExecutorGroup,
	//			&wf.WorkflowType,
	//			&wf.ExternalID,
	//			&wf.BusinessKey,
	//			&wf.State,
	//			&wf.StateVars,
	//		)
	//		if err != nil {
	//			return nil, err
	//		}
	//		workflows = append(workflows, wf)
	//	}
	//	return &workflows, nil
	//} else {
	// minutesRepair is a string like "5" or "5 minutes"; extract leading integer minutes
	mins := 0
	// A parse failure leaves mins at 0, which is the intended fallback.
	_, _ = fmt.Sscanf(minutesRepair, "%d", &mins)
	cutoff := time.Now().UTC().Add(-time.Duration(mins) * time.Minute)
	lastActiveCutoff := cutoff
	rows, err := r.db.Query(query, cutoff, executorGroup, lastActiveCutoff, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		err := rows.Scan(
			&wf.ID,
			&wf.Status,
			&wf.ExecutionCount,
			&wf.RetryCount,
			&wf.Created,
			&wf.Modified,
			&wf.NextActivation,
			&wf.Started,
			&wf.ExecutorID,
			&wf.ExecutorGroup,
			&wf.WorkflowType,
			&wf.ExternalID,
			&wf.BusinessKey,
			&wf.State,
			&wf.StateVars,
			&wf.ParentWorkflowID,
		)
		if err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}
	return &workflows, nil
	//}
}

func (r *WorkflowRepository) LockWorkflowByModified(id int64, modified time.Time) bool {
	query := `
		UPDATE workflow
		SET status = 'LOCK', executor_id = NULL, retry_count = retry_count + 1, next_activation = ` + placeholder(1) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(2) + ` AND modified = ` + placeholder(3) + `
	`
	result, err := r.db.Exec(query, formatDateInDatabase(modified), id, formatDateInDatabase(modified))
	if err != nil {
		return false
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return false
	}
	return rowsAffected == 1
}

// heldStatuses are the statuses a row can be in while a worker holds it.
const heldStatuses = `('SCHEDULED', 'EXECUTING', 'IN_PROGRESS')`

// FindHeldByExecutor returns the workflows that carry executorID, are in a status a worker
// holds, and were last modified before cutoff.
func (r *WorkflowRepository) FindHeldByExecutor(executorID int64, cutoff time.Time, limit int) (*[]domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow
		WHERE executor_id = ` + placeholder(1) + `
		  AND status IN ` + heldStatuses + `
		  AND modified < ` + placeholder(2) + `
		ORDER BY modified ASC
		LIMIT ` + placeholder(3) + `
	`
	rows, err := r.db.Query(query, executorID, formatDateInDatabase(cutoff), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		if err := rows.Scan(&wf.ID, &wf.Status, &wf.ExecutionCount, &wf.RetryCount, &wf.Created, &wf.Modified,
			&wf.NextActivation, &wf.Started, &wf.ExecutorID, &wf.ExecutorGroup, &wf.WorkflowType, &wf.ExternalID,
			&wf.BusinessKey, &wf.State, &wf.StateVars, &wf.ParentWorkflowID); err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}
	return &workflows, rows.Err()
}

// ReleaseHeldWorkflow hands a workflow back to the poller: no executor, IN_PROGRESS, due now.
// It only acts if the row is still held by executorID and untouched since modified was read,
// and reports whether it did.
func (r *WorkflowRepository) ReleaseHeldWorkflow(id int64, executorID int64, modified time.Time) bool {
	query := `
		UPDATE workflow
		SET status = 'IN_PROGRESS', executor_id = NULL, next_activation = ` + nowFunc(r.clock) + `, modified = ` + nowFunc(r.clock) + `
		WHERE id = ` + placeholder(1) + ` AND executor_id = ` + placeholder(2) + ` AND modified = ` + placeholder(3) + `
		  AND status IN ` + heldStatuses + `
	`
	result, err := r.db.Exec(query, id, executorID, formatDateInDatabase(modified))
	if err != nil {
		slog.Error("Failed to release held workflow", "error", err, "id", id)
		return false
	}
	n, err := result.RowsAffected()
	return err == nil && n == 1
}

func (r *WorkflowRepository) SearchWorkflows(req models.SearchWorkflowRequest) (*[]domain.Workflow, error) {

	whereClause, args := buildWhereClause(req)

	table, cols := "workflow", ALL_COLUMNS
	if req.Archived {
		table, cols = "workflow_archive", ALL_COLUMNS+", archived "
	}

	query := `
		SELECT ` + cols + `
		FROM ` + table + `
		` + whereClause +
		` ORDER BY id DESC
	` + buildLimitsAndOffset(req)

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		dest := []interface{}{
			&wf.ID,
			&wf.Status,
			&wf.ExecutionCount,
			&wf.RetryCount,
			&wf.Created,
			&wf.Modified,
			&wf.NextActivation,
			&wf.Started,
			&wf.ExecutorID,
			&wf.ExecutorGroup,
			&wf.WorkflowType,
			&wf.ExternalID,
			&wf.BusinessKey,
			&wf.State,
			&wf.StateVars,
			&wf.ParentWorkflowID,
		}
		if req.Archived {
			dest = append(dest, &wf.Archived)
		}
		err := rows.Scan(dest...)
		if err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}

	return &workflows, nil
}

// GetWorkflowOverview returns aggregated counts grouped by executor_group and workflow_type
func (r *WorkflowRepository) GetWorkflowOverview() ([]WorkflowOverviewRow, error) {
	query := `
SELECT
    executor_group,
    workflow_type,
    SUM(CASE WHEN status = 'NEW' THEN 1 ELSE 0 END) AS new_count,
    SUM(CASE WHEN status = 'SCHEDULED'  THEN 1 ELSE 0 END) AS scheduled_count,
    SUM(CASE WHEN status = 'EXECUTING' THEN 1 ELSE 0 END) AS executing_count,
    SUM(CASE WHEN status = 'FINISHED'  THEN 1 ELSE 0 END) AS finished_count,
    SUM(CASE WHEN status = 'IN_PROGRESS'  THEN 1 ELSE 0 END) AS in_progress_count
FROM workflow
GROUP BY executor_group, workflow_type;
	`
	rows, err := r.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []WorkflowOverviewRow
	for rows.Next() {
		var row WorkflowOverviewRow
		if err := rows.Scan(&row.ExecutorGroup, &row.WorkflowType, &row.NewCount, &row.ScheduledCount, &row.ExecutingCount, &row.FinishedCount, &row.InProgressCount); err != nil {
			return nil, err
		}
		res = append(res, row)
	}
	return res, nil
}

// GetDefinitionStateOverview returns counts by state for a given workflow type
func (r *WorkflowRepository) GetDefinitionStateOverview(workflowType string) ([]DefinitionStateRow, error) {
	query := `
SELECT
    COALESCE(state, '') AS state,
    SUM(CASE WHEN status = 'NEW' THEN 1 ELSE 0 END) AS new_count,
    SUM(CASE WHEN status = 'SCHEDULED'  THEN 1 ELSE 0 END) AS scheduled_count,
    SUM(CASE WHEN status = 'EXECUTING' THEN 1 ELSE 0 END) AS executing_count,
    SUM(CASE WHEN status = 'IN_PROGRESS'  THEN 1 ELSE 0 END) AS in_progress_count,
    SUM(CASE WHEN status = 'FINISHED'  THEN 1 ELSE 0 END) AS finished_count
FROM workflow
WHERE workflow_type = ` + placeholder(1) + `
GROUP BY COALESCE(state, '')
ORDER BY COALESCE(state, '')
	`
	rows, err := r.db.Query(query, workflowType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var res []DefinitionStateRow
	for rows.Next() {
		var row DefinitionStateRow
		if err := rows.Scan(&row.State, &row.NewCount, &row.ScheduledCount, &row.ExecutingCount, &row.InProgressCount, &row.FinishedCount); err != nil {
			return nil, err
		}
		res = append(res, row)
	}
	return res, nil
}

// GetTopExecuting returns workflows currently executing ordered by modified desc
func (r *WorkflowRepository) GetTopExecuting(limit int) (*[]domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow
		WHERE status = 'EXECUTING'
		ORDER BY modified DESC
		LIMIT ` + placeholder(1) + `
	`
	rows, err := r.db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		if err := rows.Scan(
			&wf.ID,
			&wf.Status,
			&wf.ExecutionCount,
			&wf.RetryCount,
			&wf.Created,
			&wf.Modified,
			&wf.NextActivation,
			&wf.Started,
			&wf.ExecutorID,
			&wf.ExecutorGroup,
			&wf.WorkflowType,
			&wf.ExternalID,
			&wf.BusinessKey,
			&wf.State,
			&wf.StateVars,
			&wf.ParentWorkflowID,
		); err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}
	return &workflows, nil
}

// GetNextToExecute returns upcoming workflows with status NEW or IN_PROGRESS ordered by next_activation asc
func (r *WorkflowRepository) GetNextToExecute(limit int) (*[]domain.Workflow, error) {
	query := `
		SELECT ` + ALL_COLUMNS + `
		FROM workflow
		WHERE status IN ('NEW','IN_PROGRESS')
		ORDER BY next_activation ASC
		LIMIT ` + placeholder(1) + `
	`
	rows, err := r.db.Query(query, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var workflows []domain.Workflow
	for rows.Next() {
		var wf domain.Workflow
		if err := rows.Scan(
			&wf.ID,
			&wf.Status,
			&wf.ExecutionCount,
			&wf.RetryCount,
			&wf.Created,
			&wf.Modified,
			&wf.NextActivation,
			&wf.Started,
			&wf.ExecutorID,
			&wf.ExecutorGroup,
			&wf.WorkflowType,
			&wf.ExternalID,
			&wf.BusinessKey,
			&wf.State,
			&wf.StateVars,
			&wf.ParentWorkflowID,
		); err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}
	return &workflows, nil
}

func buildLimitsAndOffset(req models.SearchWorkflowRequest) string {
	if req.Limit > 0 {
		return fmt.Sprintf(" LIMIT %d OFFSET %d", req.Limit, req.Offset)
	}
	return ""
}
func buildWhereClause(req models.SearchWorkflowRequest) (string, []interface{}) {
	var andClauses []string
	var args []interface{}

	// First, collect the OR-able identity filters: id OR external_id OR business_key
	var orClauses []string
	if req.ID != 0 {
		args = append(args, req.ID)
		orClauses = append(orClauses, fmt.Sprintf("id = %s", placeholder(len(args))))
	}
	if req.ExternalID != "" {
		args = append(args, req.ExternalID)
		orClauses = append(orClauses, fmt.Sprintf("external_id = %s", placeholder(len(args))))
	}
	if req.BusinessKey != "" {
		args = append(args, req.BusinessKey)
		orClauses = append(orClauses, fmt.Sprintf("business_key = %s", placeholder(len(args))))
	}

	// Now, add the remaining AND filters
	if req.ExecutorGroup != "" {
		args = append(args, req.ExecutorGroup)
		andClauses = append(andClauses, fmt.Sprintf("executor_group = %s", placeholder(len(args))))
	}
	if req.WorkflowType != "" {
		args = append(args, req.WorkflowType)
		andClauses = append(andClauses, fmt.Sprintf("workflow_type = %s", placeholder(len(args))))
	}
	if req.State != "" {
		args = append(args, req.State)
		andClauses = append(andClauses, fmt.Sprintf("state = %s", placeholder(len(args))))
	}
	if req.Status != "" {
		args = append(args, req.Status)
		andClauses = append(andClauses, fmt.Sprintf("status = %s", placeholder(len(args))))
	}

	// If there are any OR-able clauses, group them in parentheses and AND with others
	if len(orClauses) > 0 {
		andClauses = append(andClauses, "("+strings.Join(orClauses, " OR ")+")")
	}

	if len(andClauses) == 0 {
		return "", args
	}

	return " WHERE " + strings.Join(andClauses, " AND "), args
}

// FindExecutingByExecutors returns EXECUTING workflows owned by any of the given
// executors, longest in their current step (oldest modified) first. Only the
// columns the executors page shows are loaded: ID, WorkflowType, State,
// Modified and ExecutorID; every other field is left zero.
func (r *WorkflowRepository) FindExecutingByExecutors(executorIDs []int64, limit int) (*[]domain.Workflow, error) {
	workflows := []domain.Workflow{}
	if len(executorIDs) == 0 {
		return &workflows, nil
	}
	in, args := inClause(executorIDs, 1)
	args = append(args, limit)
	query := `
		SELECT id, workflow_type, state, modified, executor_id
		FROM workflow
		WHERE status = 'EXECUTING'
		  AND executor_id IN (` + in + `)
		ORDER BY modified ASC
		LIMIT ` + placeholder(len(args)) + `
	`
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var wf domain.Workflow
		if err := rows.Scan(&wf.ID, &wf.WorkflowType, &wf.State, &wf.Modified, &wf.ExecutorID); err != nil {
			return nil, err
		}
		workflows = append(workflows, wf)
	}
	return &workflows, rows.Err()
}

// overdueCountCap bounds the overdue count. The (status, next_activation)
// index cannot answer executor_id IS NULL, so an uncapped COUNT(*) would scan
// the whole backlog; a count of overdueCountCap+1 means "more than the cap".
const overdueCountCap = 10000

// GetOverdueSummary counts workflows that are due but not yet picked up (any
// executor group), capped at overdueCountCap+1, and returns the oldest
// next_activation among them.
func (r *WorkflowRepository) GetOverdueSummary() (count int, oldest sql.NullTime, err error) {
	return r.overdueSummary(overdueCountCap)
}

// overdueSummary is GetOverdueSummary with the count capped at limit+1. The
// oldest value is read from the bare column rather than MIN(): SQLite loses the
// column type through an aggregate and would hand back an unscannable string.
func (r *WorkflowRepository) overdueSummary(limit int) (count int, oldest sql.NullTime, err error) {
	where := `
		WHERE ` + dateBeforeNow("next_activation", r.clock) + `
		  AND status IN ('NEW', 'IN_PROGRESS')
		  AND executor_id IS NULL`
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM (SELECT 1 AS one FROM workflow%s LIMIT %d) capped`, where, limit+1)
	if err = r.db.QueryRow(countQuery).Scan(&count); err != nil || count == 0 {
		return count, oldest, err
	}
	err = r.db.QueryRow(`SELECT next_activation FROM workflow` + where + ` ORDER BY next_activation ASC LIMIT 1`).Scan(&oldest)
	if err == sql.ErrNoRows { // the row was picked up between the two queries
		err = nil
	}
	return count, oldest, err
}
