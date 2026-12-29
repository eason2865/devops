-- The order belongs to a project and a trusted pipeline kind. Switching
-- repository commits preserves the order, switching kind uses its own order.
CREATE TABLE project_pipeline (
    project_id bigint NOT NULL REFERENCES project,
    kind text NOT NULL CHECK (kind IN ('stack','site')),
    version bigint NOT NULL CHECK (version > 0),
    stages text[] NOT NULL,
    PRIMARY KEY(project_id,kind)
);

ALTER TABLE build_run
    ADD COLUMN pipeline_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN stages text[] NOT NULL DEFAULT '{}',
    ADD COLUMN stage_status jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(stage_status)='object');

-- Old queued builds have no snapshot. Historical execution is left untouched.
UPDATE build_run SET stages=CASE template_ref
    WHEN 'local-stack@1' THEN ARRAY['verify','contract','guards','api','worker','frontend']
    WHEN 'local-site@1' THEN ARRAY['unit','bundle','browser']
    END
WHERE status='pending' AND template_ref IN ('local-stack@1','local-site@1');
