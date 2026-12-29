-- Keep the original default per template kind. Empty groups on older records
-- mean one step per group, including runs queued by a previous API binary.
ALTER TABLE project_pipeline ADD COLUMN group_names text[] NOT NULL DEFAULT '{}',
    ADD COLUMN stage_groups jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(stage_groups)='array');
CREATE TABLE named_pipeline (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    kind text NOT NULL CHECK(kind IN ('site','stack')),
    name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 64),
    stages text[] NOT NULL,
    group_names text[] NOT NULL,
    stage_groups jsonb NOT NULL CHECK(jsonb_typeof(stage_groups)='array'),
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    archived boolean NOT NULL DEFAULT false,
    UNIQUE(project_id,id)
);
CREATE UNIQUE INDEX pipeline_active_name ON named_pipeline(project_id,kind,lower(name)) WHERE NOT archived;
CREATE INDEX pipeline_directory ON named_pipeline(project_id,kind,archived,id);
ALTER TABLE build_run
    ADD COLUMN pipeline_id bigint,
    ADD COLUMN group_names text[] NOT NULL DEFAULT '{}',
    ADD COLUMN pipeline_name text NOT NULL DEFAULT 'Default',
    ADD COLUMN stage_groups jsonb NOT NULL DEFAULT '[]' CHECK(jsonb_typeof(stage_groups)='array'),
    ADD FOREIGN KEY(project_id,pipeline_id) REFERENCES named_pipeline(project_id,id);
CREATE INDEX pipeline_history ON build_run(project_id,pipeline_id,created_at DESC,id DESC);

INSERT INTO access_rule(method,pattern,effect) VALUES
 ('GET','/openapi/projects/*/pipelines','allow'),
 ('POST','/openapi/projects/*/pipelines','allow'),
 ('PATCH','/openapi/projects/*/pipelines/*','allow') ON CONFLICT DO NOTHING;
