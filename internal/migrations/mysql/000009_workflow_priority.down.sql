DROP INDEX idx_workflow_group_priority_next ON workflow;
ALTER TABLE workflow_archive DROP COLUMN priority;
ALTER TABLE workflow DROP COLUMN priority;
