-- A pending deletion is a durable admission barrier, including across restarts.
ALTER TABLE build_run ADD COLUMN bundle_status text NOT NULL DEFAULT 'retained'
    CHECK (bundle_status='retained' OR
        (bundle_status IN ('pending','purged') AND status='succeeded' AND template_ref='local-stack@1'));
CREATE INDEX bundle_pending ON build_run(id) WHERE bundle_status='pending';
CREATE INDEX bundle_history ON build_run(project_id,coalesce(finished_at,created_at) DESC,id DESC)
    WHERE status='succeeded' AND template_ref='local-stack@1';
CREATE INDEX release_build ON release_plan(project_id,run_id);

-- Preserve the invariant even during rolling upgrades with older API binaries.
CREATE FUNCTION require_retained_bundle() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM build_run WHERE project_id=NEW.project_id AND id=NEW.run_id
        AND bundle_status='retained' FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Build bundle unavailable' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER release_retained BEFORE INSERT ON release_plan
    FOR EACH ROW EXECUTE FUNCTION require_retained_bundle();
CREATE TRIGGER image_retained BEFORE INSERT ON run_image
    FOR EACH ROW EXECUTE FUNCTION require_retained_bundle();
