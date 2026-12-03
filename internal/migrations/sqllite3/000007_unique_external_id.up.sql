-- External ids become unique among live workflows, so two creates racing with the same id cannot both insert.
-- Existing duplicates are kept, not deleted: every row after the lowest id is renamed <external id>#dup-<id>.
UPDATE workflow
SET external_id = external_id || '#dup-' || id
WHERE EXISTS (SELECT 1 FROM workflow o WHERE o.external_id = workflow.external_id AND o.id < workflow.id);

DROP INDEX IF EXISTS idx_workflow_external_id;
CREATE UNIQUE INDEX IF NOT EXISTS idx_workflow_external_id ON workflow (external_id);
