-- Only identifiers and filters are stored here. Git credentials, webhook secrets
-- and the trusted working directory stay on the operator's machine.
CREATE TABLE project_git (
    project_id bigint PRIMARY KEY REFERENCES project,
    repository text NOT NULL,
    branches text[] NOT NULL,
    tags text[] NOT NULL,
    enabled boolean NOT NULL,
    version bigint NOT NULL CHECK (version > 0),
    updated_by bigint NOT NULL REFERENCES principal
);

-- This receipt is inserted in the same transaction as the build. Retain both
-- identifiers because the delivery header is outside the signed request body.
CREATE TABLE git_push (
    project_id bigint NOT NULL,
    delivery uuid NOT NULL,
    event_sha text NOT NULL CHECK (event_sha ~ '^[0-9a-f]{64}$'),
    repository text NOT NULL,
    ref text NOT NULL,
    run_id bigint NOT NULL,
    PRIMARY KEY(project_id, delivery),
    UNIQUE(project_id, event_sha),
    UNIQUE(project_id, run_id),
    FOREIGN KEY(project_id, run_id) REFERENCES build_run(project_id, id)
);

INSERT INTO access_rule(method,pattern,effect)
VALUES ('GET','/openapi/projects/*/git','allow') ON CONFLICT DO NOTHING;
