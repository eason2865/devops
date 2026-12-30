-- A window governs admission only. Approval may finish before it opens,
-- and a deployment that started in time may report or recover after it ends.
ALTER TABLE release_plan
    ADD COLUMN deploy_from timestamptz,
    ADD COLUMN deploy_until timestamptz,
    ADD CONSTRAINT deployment_window CHECK (
        (deploy_from IS NULL AND deploy_until IS NULL)
        OR (deploy_from IS NOT NULL AND deploy_until IS NOT NULL
            AND deploy_from=date_trunc('second',deploy_from)
            AND deploy_until=date_trunc('second',deploy_until)
            AND deploy_from>=created_at-interval '43200 minutes'
            AND deploy_until BETWEEN created_at+interval '1 minute' AND created_at+interval '43200 minutes'
            AND deploy_from<deploy_until AND deploy_until-deploy_from<=interval '43200 minutes'
            AND approval_deadline IS NOT NULL AND approval_deadline<=deploy_until)
    );

-- Use one instant at the admission boundary, not the transaction start.
-- A historical plan has no bounds and STRICT makes the check a no-op.
CREATE FUNCTION deployment_instant(starts timestamptz, ends timestamptz)
RETURNS timestamptz LANGUAGE plpgsql VOLATILE STRICT AS $$
DECLARE
    instant timestamptz := clock_timestamp();
BEGIN
    IF instant<starts THEN
        RAISE EXCEPTION 'Deployment window not open' USING ERRCODE='23514', CONSTRAINT='deployment_window_not_open';
    ELSIF instant>=ends THEN
        RAISE EXCEPTION 'Deployment window closed' USING ERRCODE='23514', CONSTRAINT='deployment_window_closed';
    END IF;
    RETURN instant;
END;
$$;

-- BEFORE also runs for a legacy ON CONFLICT DO NOTHING retry. AFTER checks
-- again on a fresh reservation that waited for a competing unique key.
CREATE FUNCTION guard_claim_window() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM deployment_instant(deploy_from,deploy_until)
        FROM release_plan WHERE project_id=NEW.project_id AND id=NEW.release_id;
    RETURN NEW;
END;
$$;
CREATE TRIGGER claim_window BEFORE INSERT ON production_claim
    FOR EACH ROW WHEN (NOT NEW.recovery_only) EXECUTE FUNCTION guard_claim_window();
CREATE TRIGGER claim_window_inserted AFTER INSERT ON production_claim
    FOR EACH ROW WHEN (NOT NEW.recovery_only) EXECUTE FUNCTION guard_claim_window();

CREATE TABLE staging_admission (
    project_id bigint NOT NULL,
    release_id bigint NOT NULL,
    principal_id bigint NOT NULL REFERENCES principal,
    admitted_at timestamptz NOT NULL,
    PRIMARY KEY(release_id,principal_id),
    FOREIGN KEY(project_id,release_id) REFERENCES release_plan(project_id,id)
);

CREATE FUNCTION stamp_staging_admission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    SELECT deployment_instant(deploy_from,deploy_until) INTO NEW.admitted_at
        FROM release_plan WHERE project_id=NEW.project_id AND id=NEW.release_id
        AND target='staging' AND status='approved';
    RETURN NEW;
END;
$$;
CREATE TRIGGER staging_admitted BEFORE INSERT ON staging_admission
    FOR EACH ROW EXECUTE FUNCTION stamp_staging_admission();

-- Never accept a successful report on the strength of another user's GET.
-- An immutable receipt replay does not create a new row.
CREATE FUNCTION guard_staging_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM release_plan p
        WHERE p.id=NEW.release_id AND p.project_id=NEW.project_id
        AND p.target='staging' AND p.deploy_from IS NOT NULL)
        AND NOT EXISTS (SELECT FROM staging_admission a
        WHERE a.release_id=NEW.release_id AND a.project_id=NEW.project_id
        AND a.principal_id=NEW.created_by) THEN
        RAISE EXCEPTION 'Staging download required' USING ERRCODE='23514', CONSTRAINT='admission_required';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER staging_receipt AFTER INSERT ON deployment_record
    FOR EACH ROW WHEN (NEW.action='deploy' AND NEW.status='succeeded')
    EXECUTE FUNCTION guard_staging_receipt();
