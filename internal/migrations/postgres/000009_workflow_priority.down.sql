DROP INDEX IF EXISTS idx_workflow_claimable;
ALTER TABLE workflow_archive DROP COLUMN priority;
ALTER TABLE workflow DROP COLUMN priority;
