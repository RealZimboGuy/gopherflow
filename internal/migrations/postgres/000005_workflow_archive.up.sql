-- Archive tables for the built-in maintenance workflow. No foreign keys; ids keep their original values.
CREATE TABLE IF NOT EXISTS workflow_archive (
    id BIGINT PRIMARY KEY,
    status TEXT,
    execution_count INT,
    retry_count INT,
    created TIMESTAMPTZ,
    modified TIMESTAMPTZ,
    next_activation TIMESTAMPTZ,
    started TIMESTAMPTZ,
    executor_id BIGINT,
    executor_group TEXT,
    workflow_type TEXT,
    external_id TEXT,
    business_key TEXT,
    state TEXT,
    state_vars TEXT,
    parent_workflow_id BIGINT NULL,
    archived TIMESTAMPTZ NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_workflow_archive_external_id ON workflow_archive (external_id);
CREATE INDEX IF NOT EXISTS idx_workflow_archive_business_key ON workflow_archive (business_key);
CREATE INDEX IF NOT EXISTS idx_workflow_archive_type_state ON workflow_archive (workflow_type, state);
CREATE INDEX IF NOT EXISTS idx_workflow_archive_archived ON workflow_archive (archived);
CREATE INDEX IF NOT EXISTS idx_workflow_archive_parent ON workflow_archive (parent_workflow_id);

CREATE TABLE IF NOT EXISTS workflow_actions_archive (
    id BIGINT PRIMARY KEY,
    workflow_id BIGINT NOT NULL,
    execution_count INT,
    executor_id BIGINT,
    retry_count INT,
    type TEXT,
    name TEXT,
    text TEXT,
    date_time TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_workflow_actions_archive_workflow_id ON workflow_actions_archive (workflow_id);

-- parent lookups (archive eligibility, restore) scan this column; MySQL already indexes it through the foreign key.
CREATE INDEX IF NOT EXISTS idx_workflow_parent_workflow_id ON workflow (parent_workflow_id);
