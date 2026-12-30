-- An atomic submission groups independent CD approvals. There is no mutable
-- batch state to reconcile with votes, expiry, retries or recovery.
CREATE TABLE release_batch (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint NOT NULL REFERENCES project,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80 AND name=btrim(name)
        AND name !~ '[[:cntrl:]]'),
    created_by bigint NOT NULL REFERENCES principal,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE(project_id,id)
);
ALTER TABLE release_plan
    ADD COLUMN batch_id bigint,
    ADD COLUMN batch_wave integer,
    ADD FOREIGN KEY(project_id,batch_id) REFERENCES release_batch(project_id,id),
    ADD CONSTRAINT release_batch_member CHECK (
        (batch_id IS NULL AND batch_wave IS NULL) OR
        (batch_id IS NOT NULL AND batch_wave IS NOT NULL AND batch_wave BETWEEN 1 AND 20
            AND cd_id IS NOT NULL AND environment_id IS NOT NULL)
    );
CREATE UNIQUE INDEX release_batch_cd ON release_plan(project_id,batch_id,cd_id) WHERE batch_id IS NOT NULL;
CREATE UNIQUE INDEX release_batch_environment ON release_plan(project_id,batch_id,environment_id) WHERE batch_id IS NOT NULL;

-- Track the destination of every new receipt, including non-batch releases
-- that can replace a batch deployment. No pre-migration receipt can be newer
-- than a batch deployment, so the historical rows need no rewrite.
ALTER TABLE deployment_record ADD COLUMN environment_id bigint, ADD COLUMN prior_receipt bigint;
ALTER TABLE staging_admission ADD COLUMN prior_receipt bigint;
ALTER TABLE production_claim ADD COLUMN prior_receipt bigint;
CREATE INDEX deployment_environment_latest ON deployment_record(project_id,environment_id,id DESC)
    WHERE environment_id IS NOT NULL;

CREATE FUNCTION lock_receipt_environment(destination bigint) RETURNS void
LANGUAGE sql VOLATILE STRICT AS $$
    SELECT pg_advisory_xact_lock('deployment_record'::regclass::oid::int,hashint8($1))
$$;

CREATE FUNCTION pin_receipt_environment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    grouped boolean;
    staging boolean;
BEGIN
    SELECT environment_id,batch_id IS NOT NULL,target='staging' INTO STRICT NEW.environment_id,grouped,staging
        FROM release_plan WHERE project_id=NEW.project_id AND id=NEW.release_id;
    PERFORM lock_receipt_environment(NEW.environment_id);
    NEW.prior_receipt := NULL;
    IF grouped AND NEW.action='deploy' AND NEW.status='succeeded' THEN
        -- Attach the evidence seen at admission, not at report time. A late
        -- report may be recorded but cannot renew an obsolete deployment.
        IF staging THEN
            SELECT prior_receipt INTO NEW.prior_receipt FROM staging_admission
                WHERE project_id=NEW.project_id AND release_id=NEW.release_id AND principal_id=NEW.created_by;
        ELSE
            SELECT prior_receipt INTO NEW.prior_receipt FROM production_claim
                WHERE project_id=NEW.project_id AND release_id=NEW.release_id AND created_by=NEW.created_by;
        END IF;
        IF NEW.prior_receipt IS NULL THEN
            RAISE EXCEPTION 'Deployment admission required' USING ERRCODE='23514', CONSTRAINT='admission_required';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER pin_environment BEFORE INSERT ON deployment_record
    FOR EACH ROW EXECUTE FUNCTION pin_receipt_environment();

-- Only a successful item needs the second lookup. Check for a newer
-- receipt at this destination across all applications.
CREATE FUNCTION batch_progress(pid bigint,bid bigint)
RETURNS TABLE(item_id bigint,wave integer,deployment text,wave_ready boolean,prior_receipt bigint)
LANGUAGE sql STABLE AS $$
    WITH items AS (
        SELECT p.id,p.batch_wave,p.status='approved' AS approved,d.id AS event_id,d.prior_receipt AS admitted,
            CASE WHEN d.id IS NULL THEN 'waiting'
                WHEN d.status='failed' THEN 'failed'
                WHEN d.action='rollback' THEN 'rolled_back'
                WHEN d.id IS DISTINCT FROM (SELECT latest.id FROM deployment_record latest
                    WHERE latest.project_id=p.project_id AND latest.environment_id=p.environment_id
                    ORDER BY latest.id DESC LIMIT 1) THEN 'superseded'
                ELSE 'succeeded' END AS outcome
        FROM release_plan p
        LEFT JOIN LATERAL (
            SELECT r.id,r.action,r.status,r.prior_receipt FROM deployment_record r
            WHERE r.project_id=p.project_id AND r.release_id=p.id ORDER BY r.id DESC LIMIT 1
        ) d ON true
        WHERE p.project_id=$1 AND p.batch_id=$2
    ), ordered AS (
        SELECT *,coalesce(max(event_id) OVER (
            ORDER BY batch_wave GROUPS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING),0) AS expected
        FROM items
    ), checked AS (
        SELECT *,outcome='succeeded' AND admitted IS NOT DISTINCT FROM expected AND event_id>expected AS current_deploy
        FROM ordered
    ), gates AS (
        SELECT *,bool_and(approved) OVER () AND count(*) OVER ()>=2 AS all_approved,
            coalesce(bool_and(current_deploy) OVER (
                ORDER BY batch_wave GROUPS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING),true) AS prior_ready
        FROM checked
    )
    SELECT id,batch_wave,
        CASE WHEN outcome='succeeded' AND NOT (current_deploy AND prior_ready) THEN 'superseded' ELSE outcome END,
        all_approved AND prior_ready,expected
    FROM gates
$$;

CREATE FUNCTION batch_open(pid bigint,bid bigint,wave integer) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT $2 IS NULL OR EXISTS (
        SELECT FROM batch_progress($1,$2) b WHERE b.wave=$3 AND b.wave_ready
    )
$$;

-- Shared locks on earlier destinations allow peers in a wave to start
-- together. Read committed state in a new statement after every lock wait.
CREATE FUNCTION require_batch(pid bigint,rid bigint,actor bigint) RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE
    bid bigint;
    step integer;
    destination bigint;
    prior bigint;
BEGIN
    SELECT batch_id,batch_wave INTO STRICT bid,step FROM release_plan WHERE project_id=pid AND id=rid;
    IF bid IS NULL THEN RETURN NULL; END IF;
    FOR destination IN SELECT environment_id FROM release_plan
        WHERE project_id=pid AND batch_id=bid AND batch_wave<step ORDER BY environment_id LOOP
        PERFORM pg_advisory_xact_lock_shared('deployment_record'::regclass::oid::int,hashint8(destination));
    END LOOP;
    SELECT g.prior_receipt INTO prior FROM batch_progress(pid,bid) g WHERE g.item_id=rid AND g.wave_ready;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Release batch blocked' USING ERRCODE='23514', CONSTRAINT='batch_blocked';
    END IF;
    -- A receipt has no per-download token. Never overwrite the first
    -- admission: a late report must not inherit evidence from a later GET.
    -- Concurrent admissions hold shared predecessor locks until commit,
    -- so a racing insert for this actor can only have the same evidence.
    IF EXISTS (SELECT FROM staging_admission a
        WHERE a.project_id=pid AND a.release_id=rid AND a.principal_id=actor AND a.prior_receipt IS DISTINCT FROM prior)
        OR EXISTS (SELECT FROM production_claim c
        WHERE c.project_id=pid AND c.release_id=rid AND c.created_by=actor AND c.prior_receipt IS DISTINCT FROM prior) THEN
        RAISE EXCEPTION 'Stale release batch admission' USING ERRCODE='23514', CONSTRAINT='batch_stale';
    END IF;
    RETURN prior;
END;
$$;

-- BEFORE runs for a matching ON CONFLICT replay too. Never gate a receipt
-- or a rollback on later changes in another service.
CREATE FUNCTION guard_batch_claim() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.prior_receipt := require_batch(NEW.project_id,NEW.release_id,NEW.created_by);
    RETURN NEW;
END;
$$;
CREATE TRIGGER claim_batch BEFORE INSERT ON production_claim
    FOR EACH ROW EXECUTE FUNCTION guard_batch_claim();

CREATE OR REPLACE FUNCTION stamp_staging_admission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM require_release_publisher(NEW.project_id,NEW.release_id,NEW.principal_id);
    NEW.prior_receipt := require_batch(NEW.project_id,NEW.release_id,NEW.principal_id);
    SELECT coalesce(deployment_instant(deploy_from,deploy_until),clock_timestamp()) INTO NEW.admitted_at
        FROM release_plan WHERE project_id=NEW.project_id AND id=NEW.release_id
        AND target='staging' AND status='approved'
        AND (deploy_from IS NOT NULL OR publishers<>'[]' OR batch_id IS NOT NULL);
    RETURN NEW;
END;
$$;
