-- Existing production releases and operations used canary. A staging step
-- within a production path has no rollout strategy of its own.
ALTER TABLE cd_pipeline ADD COLUMN rollout_strategy text
    CHECK (rollout_strategy IN ('canary','rolling'));
UPDATE cd_pipeline c SET rollout_strategy='canary' FROM project_environment e
    WHERE (e.project_id,e.id)=(c.project_id,c.environment_id) AND e.target='production';
ALTER TABLE release_plan ADD COLUMN rollout_strategy text;
UPDATE release_plan SET rollout_strategy='canary' WHERE target='production';
ALTER TABLE release_plan ADD CHECK (
    (rollout_strategy IS NOT NULL)=(target='production')
    AND (rollout_strategy='canary' OR (cd_id IS NOT NULL AND rollout_strategy='rolling'))
);
ALTER TABLE production_claim ADD COLUMN rollout_strategy text NOT NULL DEFAULT 'canary';

-- A legacy review client has never seen the rolling strategy. Keep the
-- confirmation separate so old API replicas cannot approve a rolling plan.
ALTER TABLE release_plan ADD COLUMN confirmed_strategy text,
    ADD CHECK (confirmed_strategy IS NULL OR
               (status='approved' AND confirmed_strategy IS NOT DISTINCT FROM rollout_strategy)),
    ADD CHECK (status<>'approved' OR rollout_strategy IS DISTINCT FROM 'rolling'
               OR confirmed_strategy IS NOT DISTINCT FROM 'rolling');

-- Old API replicas omit this column. Keep a production strategy on edits,
-- but never carry it over a detour through a staging destination.
CREATE FUNCTION set_cd_rollout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM project_environment WHERE project_id=NEW.project_id
               AND id=NEW.environment_id AND target='production') THEN
        NEW.rollout_strategy := coalesce(NEW.rollout_strategy,'canary');
    ELSE
        NEW.rollout_strategy := NULL;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER cd_rollout BEFORE INSERT OR UPDATE OF environment_id,rollout_strategy ON cd_pipeline
    FOR EACH ROW EXECUTE FUNCTION set_cd_rollout();

-- During an upgrade an older API must not silently freeze canary for a
-- rolling pipeline, even when the submitted CD version is current.
CREATE FUNCTION check_release_rollout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.rollout_strategy := coalesce(NEW.rollout_strategy,'canary');
    IF NEW.cd_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM cd_pipeline WHERE project_id=NEW.project_id AND id=NEW.cd_id
          AND version=NEW.cd_version AND environment_id=NEW.environment_id
          AND rollout_strategy=NEW.rollout_strategy FOR SHARE
    ) THEN
        RAISE EXCEPTION 'Production rollout strategy changed' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER release_rollout BEFORE INSERT ON release_plan
    FOR EACH ROW WHEN (NEW.target='production') EXECUTE FUNCTION check_release_rollout();

-- BEFORE INSERT also runs on ON CONFLICT DO NOTHING retries. A legacy
-- claim cannot acquire or replay an operation approved for rolling.
CREATE FUNCTION check_claim_rollout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT FROM release_plan WHERE project_id=NEW.project_id AND id=NEW.release_id
                   AND target='production' AND rollout_strategy=NEW.rollout_strategy) THEN
        RAISE EXCEPTION 'Production claim rollout strategy mismatch' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER claim_rollout BEFORE INSERT ON production_claim
    FOR EACH ROW EXECUTE FUNCTION check_claim_rollout();
