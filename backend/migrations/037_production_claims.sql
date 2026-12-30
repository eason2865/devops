-- Only approvals already issued before the upgrade may need to adopt an
-- interrupted rollout after a gate was revoked.
ALTER TABLE release_plan ADD COLUMN legacy_production boolean NOT NULL DEFAULT false;
UPDATE release_plan SET legacy_production=true WHERE target='production' AND status='approved';
CREATE UNIQUE INDEX release_claim_source ON release_plan(project_id,id);
CREATE TABLE production_claim (
    project_id bigint NOT NULL,
    release_id bigint NOT NULL,
    operation_id text NOT NULL CHECK(operation_id ~ '^[a-f0-9]{32}$'),
    target_fingerprint text NOT NULL CHECK(target_fingerprint ~ '^[a-f0-9]{64}$'),
    created_by bigint NOT NULL REFERENCES principal,
    created_at timestamptz NOT NULL DEFAULT now(),
    recovery_only boolean NOT NULL,
    PRIMARY KEY(project_id,release_id),
    UNIQUE(project_id,operation_id),
    FOREIGN KEY(project_id,release_id) REFERENCES release_plan(project_id,id)
);
