ALTER TABLE executors DROP COLUMN queue_depth;
ALTER TABLE executors DROP COLUMN busy_workers;
ALTER TABLE executors DROP COLUMN version;
ALTER TABLE executors DROP COLUMN queue_capacity;
ALTER TABLE executors DROP COLUMN worker_count;
ALTER TABLE executors DROP COLUMN executor_group;
DROP TABLE IF EXISTS executor_stats;
