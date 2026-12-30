-- Keep the queued selection separate from the last successfully published
-- snapshot. A failed fetch must not change what any build will consume.
ALTER TABLE project_repository
    ADD COLUMN requested_pipeline_id bigint,
    ADD COLUMN requested_sources jsonb NOT NULL DEFAULT '[]'
        CHECK (jsonb_typeof(requested_sources) = 'array' AND jsonb_array_length(requested_sources) <= 8),
    ADD FOREIGN KEY (project_id,requested_pipeline_id) REFERENCES named_pipeline(project_id,id);

ALTER TABLE local_source
    ADD COLUMN source_repositories jsonb NOT NULL DEFAULT '[]'
        CHECK (jsonb_typeof(source_repositories) = 'array' AND jsonb_array_length(source_repositories) <= 8);

CREATE TABLE pipeline_source (
    project_id bigint NOT NULL,
    pipeline_id bigint NOT NULL,
    kind text NOT NULL CHECK (kind IN ('stack','site','archive')),
    git_commit text NOT NULL CHECK (git_commit ~ '^[0-9a-f]{40}$'),
    archive_sha text NOT NULL CHECK (archive_sha ~ '^[0-9a-f]{64}$'),
    extra_sources jsonb NOT NULL DEFAULT '[]'
        CHECK (jsonb_typeof(extra_sources) = 'array' AND jsonb_array_length(extra_sources) <= 8),
    repository_id bigint NOT NULL,
    source_ref text NOT NULL,
    source_repositories jsonb NOT NULL DEFAULT '[]'
        CHECK (jsonb_typeof(source_repositories) = 'array' AND jsonb_array_length(source_repositories) <= 8),
    PRIMARY KEY (project_id,pipeline_id),
    FOREIGN KEY (project_id,pipeline_id) REFERENCES named_pipeline(project_id,id),
    FOREIGN KEY (project_id,repository_id) REFERENCES project_repository(project_id,id)
);
