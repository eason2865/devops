-- Additive change: old API and workers can still read and write build_run.
CREATE TABLE release_plan (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    run_id bigint NOT NULL,
    artifact_digest text NOT NULL CHECK (artifact_digest ~ '^sha256:[0-9a-f]{64}$'),
    target text NOT NULL CHECK (target IN ('staging','production')),
    reason text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    created_by bigint NOT NULL REFERENCES principal,
    created_at timestamptz NOT NULL DEFAULT now(),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
    reviewed_by bigint REFERENCES principal,
    reviewed_at timestamptz,
    review_note text NOT NULL DEFAULT '',
    FOREIGN KEY (project_id,run_id) REFERENCES build_run(project_id,id),
    CHECK (reviewed_by IS DISTINCT FROM created_by),
    CHECK ((status='pending' AND reviewed_by IS NULL AND reviewed_at IS NULL AND review_note='')
        OR (status<>'pending' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL AND char_length(review_note) BETWEEN 1 AND 500))
);
CREATE INDEX release_project ON release_plan(project_id,id DESC);
CREATE UNIQUE INDEX release_pending ON release_plan(project_id,run_id,target) WHERE status='pending';
