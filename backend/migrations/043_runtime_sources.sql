-- A manual source selection belongs to one CI run only. The original
-- binding is never rewritten, even if the connector or a Worker restarts.
ALTER TABLE build_run
    ADD COLUMN runtime_sources jsonb,
    ADD COLUMN source_base_sha text NOT NULL DEFAULT '',
    ADD COLUMN source_lease_until timestamptz,
    ADD CONSTRAINT runtime_source_snapshot CHECK (
        (runtime_sources IS NULL AND source_base_sha='' AND source_lease_until IS NULL)
        OR (runtime_sources IS NOT NULL AND jsonb_typeof(runtime_sources)='object'
            AND source_base_sha ~ '^[0-9a-f]{64}$' AND rerun_of IS NULL
            AND (sha ~ '^[0-9a-f]{64}$' OR (sha='' AND status IN ('pending','failed','canceled'))))
    );
CREATE INDEX runtime_source_queue ON build_run(id)
    WHERE status='pending' AND runtime_sources IS NOT NULL AND sha='';

-- Keep older writers from promoting a temporary build during an upgrade.
CREATE OR REPLACE FUNCTION require_retained_bundle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM build_run WHERE project_id=NEW.project_id AND id=NEW.run_id
        AND runtime_sources IS NULL AND bundle_status='retained' FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Build bundle unavailable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION require_reusable_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM build_run WHERE project_id=NEW.project_id AND id=NEW.rerun_of
               AND runtime_sources IS NOT NULL) THEN
        RAISE EXCEPTION 'Temporary sources require a new manual selection' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER rerun_source BEFORE INSERT ON build_run
    FOR EACH ROW WHEN (NEW.rerun_of IS NOT NULL) EXECUTE FUNCTION require_reusable_source();
