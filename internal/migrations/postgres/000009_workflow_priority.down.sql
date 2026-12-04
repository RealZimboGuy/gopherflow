DROP INDEX IF EXISTS idx_workflow_group_priority_next;
ALTER TABLE workflow_archive DROP COLUMN priority;
ALTER TABLE workflow DROP COLUMN priority;
