-- Archive tables for the built-in maintenance workflow (MySQL). No foreign keys; ids keep their original values.
CREATE TABLE IF NOT EXISTS workflow_archive (
    id BIGINT PRIMARY KEY,
    status TEXT,
    execution_count INT,
    retry_count INT,
    created DATETIME(3),
    modified DATETIME(3),
    next_activation DATETIME(3),
    started DATETIME(3),
    executor_id BIGINT,
    executor_group TEXT,
    workflow_type TEXT,
    external_id TEXT,
    business_key TEXT,
    state TEXT,
    state_vars TEXT,
    parent_workflow_id BIGINT NULL,
    archived DATETIME(3) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE INDEX idx_workflow_archive_external_id ON workflow_archive (external_id(191));
CREATE INDEX idx_workflow_archive_business_key ON workflow_archive (business_key(191));
CREATE INDEX idx_workflow_archive_type_state ON workflow_archive (workflow_type(191), state(191));
CREATE INDEX idx_workflow_archive_archived ON workflow_archive (archived);
CREATE INDEX idx_workflow_archive_parent ON workflow_archive (parent_workflow_id);

CREATE TABLE IF NOT EXISTS workflow_actions_archive (
    id BIGINT PRIMARY KEY,
    workflow_id BIGINT NOT NULL,
    execution_count INT,
    executor_id BIGINT,
    retry_count INT,
    type TEXT,
    name TEXT,
    text LONGTEXT,
    date_time DATETIME(3)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

CREATE INDEX idx_workflow_actions_archive_workflow_id ON workflow_actions_archive (workflow_id);
