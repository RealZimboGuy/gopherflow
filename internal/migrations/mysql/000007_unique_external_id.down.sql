-- Back to a plain prefix index on TEXT. Rows renamed #dup-<id> by the up migration keep their new external id.
DROP INDEX idx_workflow_external_id ON workflow;
ALTER TABLE workflow MODIFY external_id TEXT;
CREATE INDEX idx_workflow_external_id ON workflow (external_id(191));
