-- Membership mutations are serialized by a project row lock. Keep the old
-- counter writable only until the last previous API image can be retired.
COMMENT ON COLUMN project.auth_epoch IS 'Compatibility with earlier API images only';

CREATE INDEX artifact_check_latest ON artifact_check(project_id,run_id,artifact_digest,id DESC)
    INCLUDE (digest_ok,archive_ok,html_ok);

-- Look up a person's release decisions and deployments by participation,
-- independently of how many releases other members have created.
CREATE INDEX release_author ON release_plan(created_by,project_id,id);
CREATE INDEX release_reviewer ON release_plan(reviewed_by,project_id,id)
    WHERE reviewed_by IS NOT NULL;
CREATE INDEX deployment_author ON deployment_record(created_by,project_id,id);
CREATE INDEX deployment_release ON deployment_record(release_id,project_id,id)
    INCLUDE (created_by);
