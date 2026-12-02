package repository

import (
	"database/sql"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// ExecutorRepository provides persistence for executors table.
type ExecutorRepository struct {
	db    *sql.DB
	clock core.Clock
}

func NewExecutorRepository(db *sql.DB, clock core.Clock) *ExecutorRepository {
	return &ExecutorRepository{db: db, clock: clock}
}

// Save inserts a new executor row and returns its ID.

func (r *ExecutorRepository) Save(e *domain.Executor) (int64, error) {
	// Ensure timestamps are set if zero; started defaults to now if unset
	started := e.Started
	if started.IsZero() {
		started = r.clock.Now().UTC()
	}
	lastActive := e.LastActive
	if lastActive.IsZero() {
		lastActive = started
	}
	vals := []interface{}{
		e.Name, formatDateInDatabase(started), formatDateInDatabase(lastActive),
		nullableString(e.Group), nullableInt(e.WorkerCount), nullableInt(e.QueueCapacity), nullableString(e.Version),
	}
	pps := make([]string, len(vals))
	for i := range vals {
		pps[i] = placeholder(i + 1)
	}
	base := `INSERT INTO executors (name, started, last_active, executor_group, worker_count, queue_capacity, version) VALUES (` + strings.Join(pps, ", ") + `)`
	if supportsReturning() {
		query := base + " RETURNING id"
		if err := r.db.QueryRow(query, vals...).Scan(&e.ID); err != nil {
			return 0, err
		}
	} else {
		res, err := r.db.Exec(base, vals...)
		if err != nil {
			return 0, err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return 0, err
		}
		e.ID = id
	}
	// Update struct with any defaults we applied
	e.Started = started
	e.LastActive = lastActive
	return e.ID, nil
}

// UpdateHeartbeat sets last_active and the latest busy worker and queue depth
// readings for the executor id.
func (r *ExecutorRepository) UpdateHeartbeat(id int64, ts time.Time, busyWorkers int, queueDepth int) error {
	query := `UPDATE executors SET last_active = ` + placeholder(1) + `, busy_workers = ` + placeholder(2) +
		`, queue_depth = ` + placeholder(3) + ` WHERE id = ` + placeholder(4)
	_, err := r.db.Exec(query, formatDateInDatabase(ts), busyWorkers, queueDepth, id)
	return err
}

const executorColumns = `id, name, started, last_active, executor_group, worker_count, queue_capacity, version, busy_workers, queue_depth`

func (r *ExecutorRepository) GetExecutorsByLastActive(limit int) ([]*domain.Executor, error) {
	query := `SELECT ` + executorColumns + ` FROM executors ORDER BY last_active DESC LIMIT ` + placeholder(1)
	return r.queryExecutors(query, limit)
}

// GetExecutorsActiveSince returns executors with last_active >= since, newest id first.
func (r *ExecutorRepository) GetExecutorsActiveSince(since time.Time) ([]*domain.Executor, error) {
	query := `SELECT ` + executorColumns + ` FROM executors WHERE ` +
		dateOnOrAfterPlaceholder("last_active", 1) + ` ORDER BY id DESC`
	return r.queryExecutors(query, formatDateInDatabase(since))
}

func (r *ExecutorRepository) queryExecutors(query string, args ...interface{}) ([]*domain.Executor, error) {
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var executors []*domain.Executor
	for rows.Next() {
		var e domain.Executor
		var group, version sql.NullString
		var workers, capacity, busy, depth sql.NullInt64
		if err := rows.Scan(&e.ID, &e.Name, &e.Started, &e.LastActive,
			&group, &workers, &capacity, &version, &busy, &depth); err != nil {
			return nil, err
		}
		e.Group = group.String
		e.Version = version.String
		e.WorkerCount = int(workers.Int64)
		e.QueueCapacity = int(capacity.Int64)
		e.BusyWorkers = int(busy.Int64)
		e.QueueDepth = int(depth.Int64)
		executors = append(executors, &e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return executors, nil
}

// nullableString maps the empty string ("unknown") to NULL.
func nullableString(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// nullableInt maps zero ("unknown") to NULL.
func nullableInt(n int) interface{} {
	if n == 0 {
		return nil
	}
	return n
}
