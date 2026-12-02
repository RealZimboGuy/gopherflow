package repository

import (
	"database/sql"
	"strings"
	"time"

	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/core"
	"github.com/RealZimboGuy/gopherflow/pkg/gopherflow/domain"
)

// ExecutorStatsRepository provides persistence for the executor_stats table.
type ExecutorStatsRepository struct {
	db    *sql.DB
	clock core.Clock
}

func NewExecutorStatsRepository(db *sql.DB, clock core.Clock) *ExecutorStatsRepository {
	return &ExecutorStatsRepository{db: db, clock: clock}
}

// Save inserts one stats bucket row.
func (r *ExecutorStatsRepository) Save(s *domain.ExecutorStat) error {
	vals := []interface{}{
		s.ExecutorID, formatDateInDatabase(s.Bucket), s.RunsFinished, s.Errors,
		s.Retries, s.Repairs, s.BusyWorkers, s.QueueDepth,
	}
	pps := make([]string, len(vals))
	for i := range vals {
		pps[i] = placeholder(i + 1)
	}
	query := `INSERT INTO executor_stats (executor_id, bucket, runs_finished, errors, retries, repairs, busy_workers, queue_depth) VALUES (` +
		strings.Join(pps, ", ") + `)`
	_, err := r.db.Exec(query, vals...)
	return err
}

// FindSince returns rows for the given executors with bucket >= since, oldest bucket first.
func (r *ExecutorStatsRepository) FindSince(executorIDs []int64, since time.Time) ([]domain.ExecutorStat, error) {
	if len(executorIDs) == 0 {
		return nil, nil
	}
	in, args := inClause(executorIDs, 1)
	args = append(args, formatDateInDatabase(since))
	query := `SELECT executor_id, bucket, runs_finished, errors, retries, repairs, busy_workers, queue_depth FROM executor_stats WHERE executor_id IN (` +
		in + `) AND ` + dateOnOrAfterPlaceholder("bucket", len(args)) + ` ORDER BY bucket ASC, executor_id ASC`
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.ExecutorStat
	for rows.Next() {
		var s domain.ExecutorStat
		if err := rows.Scan(&s.ExecutorID, &s.Bucket, &s.RunsFinished, &s.Errors,
			&s.Retries, &s.Repairs, &s.BusyWorkers, &s.QueueDepth); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// SumRunsByExecutor returns total runs_finished per executor; executors with no rows are absent.
func (r *ExecutorStatsRepository) SumRunsByExecutor(executorIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if len(executorIDs) == 0 {
		return out, nil
	}
	in, args := inClause(executorIDs, 1)
	query := `SELECT executor_id, SUM(runs_finished) FROM executor_stats WHERE executor_id IN (` +
		in + `) GROUP BY executor_id`
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, sum int64
		if err := rows.Scan(&id, &sum); err != nil {
			return nil, err
		}
		out[id] = sum
	}
	return out, rows.Err()
}

// DeleteOlderThan removes rows with bucket < cutoff and returns the number deleted.
func (r *ExecutorStatsRepository) DeleteOlderThan(cutoff time.Time) (int64, error) {
	res, err := r.db.Exec(`DELETE FROM executor_stats WHERE `+dateBeforePlaceholder("bucket", 1), formatDateInDatabase(cutoff))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// inClause builds a comma-separated placeholder list starting at index start,
// and the matching args.
func inClause(ids []int64, start int) (string, []interface{}) {
	pps := make([]string, len(ids))
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		pps[i] = placeholder(start + i)
		args[i] = id
	}
	return strings.Join(pps, ", "), args
}
