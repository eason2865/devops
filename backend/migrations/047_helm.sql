-- Helm stores references and file digests only. In particular, an old API
-- must not switch the strategy while leaving an unseen Helm configuration.
ALTER TABLE cd_pipeline
    DROP CONSTRAINT cd_pipeline_rollout_strategy_check,
    ADD COLUMN helm jsonb,
    ADD CONSTRAINT cd_pipeline_strategy CHECK (rollout_strategy IN ('canary','rolling','helm')),
    ADD CONSTRAINT cd_pipeline_helm CHECK (
        (helm IS NOT NULL) = (rollout_strategy IS NOT DISTINCT FROM 'helm')
        AND (helm IS NULL OR (
            jsonb_typeof(helm)='object'
            AND helm ?& ARRAY['release','chart','version','chart_digest','values_digest','image_key']
            AND helm - ARRAY['release','chart','version','chart_digest','values_digest','image_key']='{}'
        ))
    );

-- Replace the production and explicit approval checks from 046. Keep the
-- separate guard tying any supplied confirmation to the approved strategy.
ALTER TABLE release_plan
    DROP CONSTRAINT release_plan_check4,
    DROP CONSTRAINT release_plan_check6,
    ADD COLUMN helm jsonb,
    ADD CONSTRAINT release_plan_strategy CHECK (
        (rollout_strategy IS NOT NULL)=(target='production')
        AND (rollout_strategy='canary' OR (cd_id IS NOT NULL AND rollout_strategy IN ('rolling','helm')))
    ),
    ADD CONSTRAINT release_plan_helm CHECK (
        (helm IS NOT NULL) = (rollout_strategy IS NOT DISTINCT FROM 'helm')
    ),
    ADD CONSTRAINT release_plan_confirmation CHECK (
        status<>'approved' OR rollout_strategy NOT IN ('rolling','helm')
        OR confirmed_strategy IS NOT DISTINCT FROM rollout_strategy
    );

-- Verify the entire production snapshot under the original CD lock, even
-- when older replicas are still handling requests during an upgrade.
CREATE OR REPLACE FUNCTION check_release_rollout() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.rollout_strategy := coalesce(NEW.rollout_strategy,'canary');
    IF NEW.cd_id IS NOT NULL AND NOT EXISTS (
        SELECT FROM cd_pipeline WHERE project_id=NEW.project_id AND id=NEW.cd_id
          AND version=NEW.cd_version AND environment_id=NEW.environment_id
          AND rollout_strategy=NEW.rollout_strategy AND helm IS NOT DISTINCT FROM NEW.helm FOR SHARE
    ) THEN
        RAISE EXCEPTION 'Production rollout strategy or Helm settings changed' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
