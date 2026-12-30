-- Only a trusted operator may admit an externally verified production image.
-- Reauthorizing a digest creates a new permit. Old approvals never revive.
CREATE TABLE external_image_permit (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL,
    cd_id bigint NOT NULL,
    cd_version bigint NOT NULL CHECK(cd_version > 0),
    environment_id bigint NOT NULL,
    environment_version bigint NOT NULL CHECK(environment_version > 0),
    image text NOT NULL CHECK(length(image) <= 512
        AND image ~ '^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?[.])+[a-z]([a-z0-9-]{0,61}[a-z0-9])?(:[1-9][0-9]{0,4})?(/[a-z0-9]+([._-][a-z0-9]+)*)+@sha256:[a-f0-9]{64}$'
        AND length(split_part(split_part(image,'/',1),':',1)) <= 253
        AND coalesce(substring(split_part(image,'/',1) FROM ':([0-9]{1,5})$')::integer,443) <= 65535),
    evidence text NOT NULL CHECK(char_length(btrim(evidence)) BETWEEN 1 AND 240 AND evidence !~ '[[:cntrl:]]'),
    issued_by text NOT NULL CHECK(char_length(issued_by) BETWEEN 1 AND 128),
    issued_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL CHECK(expires_at > issued_at AND expires_at <= issued_at + interval '30 days'),
    revoked_at timestamptz,
    revoked_by text,
    lock_version smallint NOT NULL DEFAULT 1 CHECK(lock_version=1),
    CHECK ((revoked_at IS NULL AND revoked_by IS NULL) OR
           (revoked_at IS NOT NULL AND revoked_by IS NOT NULL AND length(revoked_by) BETWEEN 1 AND 128)),
    FOREIGN KEY(project_id,cd_id) REFERENCES cd_pipeline(project_id,id),
    FOREIGN KEY(project_id,environment_id) REFERENCES project_environment(project_id,id),
    UNIQUE(project_id,id,cd_id,cd_version,environment_id,environment_version,image)
);
CREATE INDEX external_image_choices ON external_image_permit(project_id,cd_id,id DESC)
    WHERE revoked_at IS NULL;

ALTER TABLE release_plan
    ALTER COLUMN run_id DROP NOT NULL,
    ADD COLUMN permit_id bigint,
    ADD CONSTRAINT release_source CHECK (
        (run_id IS NOT NULL AND permit_id IS NULL) OR
        (run_id IS NULL AND permit_id IS NOT NULL AND target='production' AND cd_id IS NOT NULL
         AND environment_id IS NOT NULL AND image IS NOT NULL AND artifact_digest=split_part(image,'@',2))),
    ADD FOREIGN KEY(project_id,permit_id,cd_id,cd_version,environment_id,environment_version,image)
        REFERENCES external_image_permit(project_id,id,cd_id,cd_version,environment_id,environment_version,image),
    ADD UNIQUE(project_id,id,permit_id,artifact_digest);
CREATE UNIQUE INDEX release_pending_external ON release_plan(project_id,environment_id,image)
    WHERE status='pending' AND run_id IS NULL;

-- Exactly one composite FK applies to each record, even when run_id is NULL.
ALTER TABLE deployment_record
    ALTER COLUMN run_id DROP NOT NULL,
    ADD COLUMN permit_id bigint,
    ADD CHECK ((run_id IS NOT NULL AND permit_id IS NULL) OR
               (run_id IS NULL AND permit_id IS NOT NULL AND target='production')),
    ADD FOREIGN KEY(project_id,release_id,permit_id,artifact_digest)
        REFERENCES release_plan(project_id,id,permit_id,artifact_digest);

DROP TRIGGER release_retained ON release_plan;
CREATE TRIGGER release_retained BEFORE INSERT ON release_plan
    FOR EACH ROW WHEN (NEW.run_id IS NOT NULL) EXECUTE FUNCTION require_retained_bundle();
INSERT INTO access_rule(method,pattern,effect)
    VALUES('GET','/openapi/projects/*/cd_pipelines/*/images','allow') ON CONFLICT DO NOTHING;
