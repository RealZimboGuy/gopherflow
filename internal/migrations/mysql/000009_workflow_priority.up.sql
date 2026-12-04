-- Workflow priority: 0 normal, 1 low. Low-priority work may hold at most a share of a node's workers.
ALTER TABLE workflow ADD COLUMN priority SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE workflow_archive ADD COLUMN priority SMALLINT NOT NULL DEFAULT 0;
-- MySQL has no partial indexes: status in the key keeps finished history out of the claim's range.
CREATE INDEX idx_workflow_claimable ON workflow (executor_group(191), priority, status(191), next_activation);
