CREATE TABLE project_resource(
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    kind text NOT NULL CHECK(kind IN ('kubernetes','vm')),
    name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 64),
    address text NOT NULL CHECK(char_length(address) BETWEEN 1 AND 253),
    enabled boolean NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    UNIQUE(project_id,id),
    UNIQUE(project_id,kind,address)
);
CREATE UNIQUE INDEX resource_name ON project_resource(project_id,kind,lower(name));
CREATE TABLE project_environment(
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    resource_id bigint NOT NULL,
    name text NOT NULL CHECK(char_length(name) BETWEEN 1 AND 64),
    target text NOT NULL CHECK(target IN ('staging','production')),
    namespace text NOT NULL,
    enabled boolean NOT NULL,
    version bigint NOT NULL DEFAULT 1 CHECK(version>0),
    UNIQUE(project_id,id),
    FOREIGN KEY (project_id,resource_id) REFERENCES project_resource(project_id,id)
);
CREATE UNIQUE INDEX environment_name ON project_environment(project_id,lower(name));
ALTER TABLE cd_pipeline ADD FOREIGN KEY(project_id,environment_id) REFERENCES project_environment(project_id,id);
ALTER TABLE release_plan ADD FOREIGN KEY(project_id,environment_id) REFERENCES project_environment(project_id,id);
INSERT INTO access_rule(method,pattern,effect) VALUES
 ('GET','/openapi/projects/*/environments','allow') ON CONFLICT DO NOTHING;
