CREATE TABLE IF NOT EXISTS executor_stats (
    executor_id   INTEGER     NOT NULL,
    bucket        DATETIME NOT NULL,
    runs_finished INTEGER NOT NULL,
    errors        INTEGER NOT NULL,
    retries       INTEGER NOT NULL,
    repairs       INTEGER NOT NULL,
    busy_workers  INTEGER NOT NULL,
    queue_depth   INTEGER NOT NULL,
    PRIMARY KEY (executor_id, bucket)
);
ALTER TABLE executors ADD COLUMN executor_group TEXT NULL;
ALTER TABLE executors ADD COLUMN worker_count INTEGER NULL;
ALTER TABLE executors ADD COLUMN queue_capacity INTEGER NULL;
ALTER TABLE executors ADD COLUMN version TEXT NULL;
ALTER TABLE executors ADD COLUMN busy_workers INTEGER NULL;
ALTER TABLE executors ADD COLUMN queue_depth INTEGER NULL;
