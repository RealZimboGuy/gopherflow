DROP INDEX idx_workflow_claimable ON workflow;
ALTER TABLE workflow_archive DROP COLUMN priority;
ALTER TABLE workflow DROP COLUMN priority;
