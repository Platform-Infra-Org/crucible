-- +goose Up
-- A hosted cluster lab's kind, counted against its own cap (spec 2026-12-06 §1.3): vcluster | namespace; empty for any other lab.
ALTER TABLE lab_instances ADD COLUMN cluster_isolation TEXT NOT NULL DEFAULT '' CHECK (cluster_isolation IN ('', 'vcluster', 'namespace'));
UPDATE lab_instances SET cluster_isolation = 'vcluster' WHERE runtime = 'cluster' AND cluster_context = 'crucible-hosted';

-- +goose Down
ALTER TABLE lab_instances DROP COLUMN cluster_isolation;
