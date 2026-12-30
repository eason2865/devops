-- A first checkout is asynchronous. Until publication (including after a
-- failed attempt), the new CI must never inherit its project's Git tree.
ALTER TABLE named_pipeline ADD COLUMN source_request jsonb
    CHECK (source_request IS NULL OR (jsonb_typeof(source_request) = 'object' AND NOT archived));

CREATE FUNCTION complete_initial_checkout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE named_pipeline SET source_request = NULL
        WHERE project_id = NEW.project_id AND id = NEW.pipeline_id AND source_request IS NOT NULL;
    RETURN NEW;
END $$;
CREATE TRIGGER pipeline_source_published AFTER INSERT OR UPDATE ON pipeline_source
    FOR EACH ROW EXECUTE FUNCTION complete_initial_checkout();

-- Protect against older API replicas during a rolling upgrade.
CREATE FUNCTION guard_initial_checkout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM named_pipeline WHERE project_id = NEW.project_id
               AND id = NEW.pipeline_id AND source_request IS NOT NULL) THEN
        RAISE EXCEPTION 'pipeline requires a successful initial checkout' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER build_source_required BEFORE INSERT ON build_run
    FOR EACH ROW WHEN (NEW.pipeline_id IS NOT NULL) EXECUTE FUNCTION guard_initial_checkout();
