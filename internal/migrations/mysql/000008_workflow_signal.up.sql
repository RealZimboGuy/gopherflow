-- Signals sent to workflows; delivered (consumed) at the start of the workflow's next run.
CREATE TABLE IF NOT EXISTS workflow_signal (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    workflow_id BIGINT NOT NULL,
    name VARCHAR(255) NOT NULL,
    payload LONGTEXT,
    target_state VARCHAR(255),
    created DATETIME(3) NOT NULL,
    consumed DATETIME(3) NULL,
    INDEX idx_workflow_signal_pending (workflow_id, consumed)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
