-- Operators bind reviewed Git snapshots through the worker CLI. Store no
-- path, URL, credentials, executable commands or host build configuration.
CREATE TABLE local_source (
    project_id bigint PRIMARY KEY REFERENCES project,
    kind text NOT NULL CHECK (kind IN ('stack','site')),
    git_commit text NOT NULL CHECK (git_commit ~ '^[0-9a-f]{40}$'),
    archive_sha text NOT NULL CHECK (archive_sha ~ '^[0-9a-f]{64}$')
);
