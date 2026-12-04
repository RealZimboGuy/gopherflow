-- Workflow priority: 0 normal, 1 low. Low-priority work may hold at most a share of a node's workers.
ALTER TABLE workflow ADD COLUMN priority SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE workflow_archive ADD COLUMN priority SMALLINT NOT NULL DEFAULT 0;
CREATE INDEX idx_workflow_group_priority_next ON workflow (executor_group(191), priority, next_activation);
