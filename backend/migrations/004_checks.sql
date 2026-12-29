-- Append-only results. A rerun is another sample, never an edit of a past result.
CREATE TABLE artifact_check (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    run_id bigint NOT NULL,
    created_by bigint NOT NULL REFERENCES principal,
    created_at timestamptz NOT NULL DEFAULT now(),
    artifact_digest text NOT NULL CHECK (artifact_digest ~ '^sha256:[0-9a-f]{64}$'),
    digest_ok boolean NOT NULL,
    archive_ok boolean NOT NULL,
    html_ok boolean NOT NULL,
    FOREIGN KEY (project_id,run_id) REFERENCES build_run(project_id,id)
);
CREATE INDEX check_project ON artifact_check(project_id,id DESC);
