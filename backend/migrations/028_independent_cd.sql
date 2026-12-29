-- The build referenced by each release already stores its immutable CI identity.
-- Drop only the CD configuration's source constraint, preserving every release.
ALTER TABLE cd_pipeline DROP COLUMN pipeline_id;
