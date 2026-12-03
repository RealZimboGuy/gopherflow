-- Signals sent to workflows; delivered (consumed) at the start of the workflow's next run.
CREATE TABLE IF NOT EXISTS workflow_signal (
    id BIGSERIAL PRIMARY KEY,
    workflow_id BIGINT NOT NULL,
    name TEXT NOT NULL,
    payload TEXT,
    target_state TEXT,
    created TIMESTAMPTZ NOT NULL,
    consumed TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_workflow_signal_pending ON workflow_signal (workflow_id, consumed);
