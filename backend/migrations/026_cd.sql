-- A CD pipeline chooses one CI identity and one operator-managed environment.
-- Environment foreign keys are installed with project_environment in 027.
CREATE TABLE cd_pipeline (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 64),
    pipeline_id bigint,
    environment_id bigint NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    enabled boolean NOT NULL,
    FOREIGN KEY(project_id,pipeline_id) REFERENCES named_pipeline(project_id,id),
    UNIQUE(project_id,id)
);
CREATE UNIQUE INDEX cd_pipeline_name ON cd_pipeline(project_id,lower(name));
ALTER TABLE release_plan
    ADD COLUMN cd_id bigint,
    ADD COLUMN cd_name text NOT NULL DEFAULT 'Default',
    ADD COLUMN cd_version bigint NOT NULL DEFAULT 0,
    ADD COLUMN environment_id bigint,
    ADD COLUMN environment_name text NOT NULL DEFAULT '',
    ADD COLUMN environment_version bigint NOT NULL DEFAULT 0,
    ADD FOREIGN KEY(project_id,cd_id) REFERENCES cd_pipeline(project_id,id),
    ADD CHECK ((cd_id IS NULL AND environment_id IS NULL AND cd_version=0 AND environment_version=0)
        OR (cd_id IS NOT NULL AND environment_id IS NOT NULL AND cd_version>0 AND environment_version>0));
CREATE INDEX cd_history ON release_plan(project_id,cd_id,id DESC);
INSERT INTO access_rule(method,pattern,effect) VALUES
 ('GET','/openapi/projects/*/cd_pipelines','allow'),
 ('POST','/openapi/projects/*/cd_pipelines','allow'),
 ('PATCH','/openapi/projects/*/cd_pipelines/*','allow') ON CONFLICT DO NOTHING;
