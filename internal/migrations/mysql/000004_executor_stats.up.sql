CREATE TABLE IF NOT EXISTS executor_stats (
    executor_id   BIGINT      NOT NULL,
    bucket        DATETIME(3) NOT NULL,
    runs_finished INT NOT NULL,
    errors        INT NOT NULL,
    retries       INT NOT NULL,
    repairs       INT NOT NULL,
    busy_workers  INT NOT NULL,
    queue_depth   INT NOT NULL,
    PRIMARY KEY (executor_id, bucket)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
ALTER TABLE executors ADD COLUMN executor_group TEXT NULL;
ALTER TABLE executors ADD COLUMN worker_count INT NULL;
ALTER TABLE executors ADD COLUMN queue_capacity INT NULL;
ALTER TABLE executors ADD COLUMN version TEXT NULL;
ALTER TABLE executors ADD COLUMN busy_workers INT NULL;
ALTER TABLE executors ADD COLUMN queue_depth INT NULL;
