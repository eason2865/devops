-- Editing and running the same pipeline have independent lists and versions.
-- No row or an explicit empty list preserves the project's role grants.
CREATE TABLE ci_edit_policy (
    project_id bigint NOT NULL REFERENCES project,
    pipeline_id bigint,
    member_ids bigint[] NOT NULL CHECK (cardinality(member_ids)=0 OR valid_approver_ids(member_ids)),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    FOREIGN KEY (project_id,pipeline_id) REFERENCES named_pipeline(project_id,id)
);
CREATE UNIQUE INDEX ci_edit_policy_key ON ci_edit_policy(project_id,coalesce(pipeline_id,0));

-- Serialize edits against policy writes, including the first restriction.
-- Read grants and list membership in fresh statements after acquiring the lock.
CREATE FUNCTION lock_ci_edit_access(pid bigint) RETURNS void
LANGUAGE sql VOLATILE STRICT AS $$
    SELECT pg_advisory_xact_lock_shared('ci_edit_policy'::regclass::oid::int,hashint8($1))
$$;

-- This list can only narrow permissions. Callers still check active accounts
-- and project roles. Rejoining a project creates a different membership ID.
CREATE FUNCTION ci_edit_allowed(pid bigint, pipeline bigint, actor bigint) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (
        SELECT FROM ci_edit_policy policy
        WHERE policy.project_id=$1 AND coalesce(policy.pipeline_id,0)=coalesce($2,0)
            AND cardinality(policy.member_ids)>0
            AND NOT EXISTS (SELECT FROM principal WHERE id=$3 AND is_admin AND active)
            AND NOT EXISTS (SELECT FROM member m
                WHERE m.project_id=$1 AND m.principal_id=$3 AND m.id=ANY(policy.member_ids))
    )
$$;

CREATE FUNCTION ci_edit_members(pid bigint)
RETURNS TABLE(id bigint,display_name text,eligible boolean)
LANGUAGE sql STABLE AS $$
    SELECT m.id,p.display_name,p.active AND NOT p.is_admin
        AND grants_for(m.roles) @> ARRAY['pipeline.view','pipeline.edit']
    FROM member m JOIN principal p ON p.id=m.principal_id
    WHERE m.project_id=$1
$$;
