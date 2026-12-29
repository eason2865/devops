-- A pending approval reserves one actual destination. Distinct CD pipelines
-- pointing at the same environment must still share that reservation.
CREATE UNIQUE INDEX release_pending_environment
    ON release_plan(project_id,run_id,environment_id)
    WHERE status='pending' AND environment_id IS NOT NULL;
CREATE UNIQUE INDEX release_pending_default
    ON release_plan(project_id,run_id,target)
    WHERE status='pending' AND environment_id IS NULL;
DROP INDEX release_pending;
