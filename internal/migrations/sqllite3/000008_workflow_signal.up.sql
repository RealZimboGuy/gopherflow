-- Signals sent to workflows; delivered (consumed) at the start of the workflow's next run.
CREATE TABLE IF NOT EXISTS workflow_signal (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    workflow_id INTEGER NOT NULL,
    name TEXT NOT NULL,
    payload TEXT,
    target_state TEXT,
    created DATETIME NOT NULL,
    consumed DATETIME
);
CREATE INDEX IF NOT EXISTS idx_workflow_signal_pending ON workflow_signal (workflow_id, consumed);
