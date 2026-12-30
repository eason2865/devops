-- Remote access is pinned by a separate project+URL policy on the Git connector.
-- The database never stores Git credentials or accepts an executable command.
CREATE TABLE project_repository (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    name text NOT NULL,
    url text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('stack','site')),
    enabled boolean NOT NULL,
    version bigint NOT NULL DEFAULT 1,
    operation text NOT NULL DEFAULT '' CHECK (operation IN ('','probe','sync')),
    state text NOT NULL DEFAULT 'idle' CHECK (state IN ('idle','pending','failed','succeeded')),
    error text NOT NULL DEFAULT '',
    refs jsonb NOT NULL DEFAULT '[]',
    requested_ref text NOT NULL DEFAULT '',
    requested_commit text NOT NULL DEFAULT '',
    requested_by bigint REFERENCES principal,
    requested_at timestamptz,
    lease_until timestamptz,
    expected_sha text NOT NULL DEFAULT '',
    UNIQUE(project_id,id),
    UNIQUE(project_id,url)
);
CREATE UNIQUE INDEX repository_name ON project_repository(project_id,lower(name));
CREATE UNIQUE INDEX repository_sync ON project_repository(project_id) WHERE state='pending' AND operation='sync';
CREATE INDEX repository_queue ON project_repository(requested_at) WHERE state='pending';
ALTER TABLE local_source ADD COLUMN repository_id bigint,
    ADD COLUMN source_ref text NOT NULL DEFAULT '',
    ADD FOREIGN KEY (project_id,repository_id) REFERENCES project_repository(project_id,id);
