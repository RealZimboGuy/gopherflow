-- Workflow priority: 0 normal, 1 low. Low-priority work may hold at most a share of a node's workers.
ALTER TABLE workflow ADD COLUMN priority SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE workflow_archive ADD COLUMN priority SMALLINT NOT NULL DEFAULT 0;
-- Partial: only claimable rows, so finished history never sits in the claim's range.
CREATE INDEX IF NOT EXISTS idx_workflow_claimable ON workflow (executor_group, priority, next_activation)
    WHERE executor_id IS NULL AND status IN ('NEW', 'IN_PROGRESS');
