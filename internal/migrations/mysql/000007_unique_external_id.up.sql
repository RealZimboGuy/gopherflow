-- External ids become unique among live workflows, so two creates racing with the same id cannot both insert.
-- Existing duplicates are kept, not deleted: every row after the lowest id is renamed <external id>#dup-<id>.
UPDATE workflow w
JOIN (SELECT external_id, MIN(id) AS keep_id FROM workflow GROUP BY external_id HAVING COUNT(*) > 1) d
  ON w.external_id = d.external_id AND w.id <> d.keep_id
SET w.external_id = CONCAT(w.external_id, '#dup-', w.id);

-- A unique index on a TEXT column needs a prefix, and a 191-character prefix would treat two long ids that
-- share their first 191 characters as the same id. VARCHAR(512) is indexed in full.
DROP INDEX idx_workflow_external_id ON workflow;
ALTER TABLE workflow MODIFY external_id VARCHAR(512);
CREATE UNIQUE INDEX idx_workflow_external_id ON workflow (external_id);
