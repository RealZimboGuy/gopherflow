-- Back to a plain index. Rows renamed #dup-<id> by the up migration keep their new external id.
DROP INDEX IF EXISTS idx_workflow_external_id;
CREATE INDEX IF NOT EXISTS idx_workflow_external_id ON workflow (external_id);
