-- Named CD pipelines have independent editor and requester lists. Policy
-- changes never invalidate a delivery snapshot or a pending approval.
CREATE TABLE cd_edit_policy (
    project_id bigint NOT NULL,
    cd_id bigint NOT NULL,
    member_ids bigint[] NOT NULL CHECK (cardinality(member_ids)=0 OR valid_approver_ids(member_ids)),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    PRIMARY KEY (project_id,cd_id),
    FOREIGN KEY (project_id,cd_id) REFERENCES cd_pipeline(project_id,id)
);
CREATE TABLE cd_request_policy (
    project_id bigint NOT NULL,
    cd_id bigint NOT NULL,
    member_ids bigint[] NOT NULL CHECK (cardinality(member_ids)=0 OR valid_approver_ids(member_ids)),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    PRIMARY KEY (project_id,cd_id),
    FOREIGN KEY (project_id,cd_id) REFERENCES cd_pipeline(project_id,id)
);

-- Serialize admission with policy updates, including the first restriction.
-- Callers recheck roles and list membership in fresh statements after waiting.
CREATE FUNCTION lock_cd_edit_access(pid bigint) RETURNS void
LANGUAGE sql VOLATILE STRICT AS $$
    SELECT pg_advisory_xact_lock_shared('cd_edit_policy'::regclass::oid::int,hashint8($1))
$$;
CREATE FUNCTION lock_cd_request_access(pid bigint) RETURNS void
LANGUAGE sql VOLATILE STRICT AS $$
    SELECT pg_advisory_xact_lock_shared('cd_request_policy'::regclass::oid::int,hashint8($1))
$$;

-- Missing and empty lists preserve project grants. Keep membership IDs
-- after removal so rejoining never reactivates a stale grant.
CREATE FUNCTION cd_member_allowed(pid bigint, ids bigint[], actor bigint) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT coalesce(cardinality($2),0)=0 OR EXISTS (
        SELECT FROM principal p WHERE p.id=$3 AND p.active AND
            (p.is_admin OR EXISTS (SELECT FROM member m
                WHERE m.project_id=$1 AND m.principal_id=p.id AND m.id=ANY($2)))
    )
$$;
CREATE FUNCTION cd_edit_allowed(pid bigint, cd bigint, actor bigint) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT cd_member_allowed($1,
        (SELECT member_ids FROM cd_edit_policy WHERE project_id=$1 AND cd_id=$2),$3)
$$;
CREATE FUNCTION cd_request_allowed(pid bigint, cd bigint, actor bigint) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT cd_member_allowed($1,
        (SELECT member_ids FROM cd_request_policy WHERE project_id=$1 AND cd_id=$2),$3)
$$;

CREATE FUNCTION cd_edit_members(pid bigint)
RETURNS TABLE(id bigint,display_name text,eligible boolean)
LANGUAGE sql STABLE AS $$
    SELECT m.id,p.display_name,p.active AND NOT p.is_admin
        AND grants_for(m.roles) @> ARRAY['release.view','pipeline.edit']
    FROM member m JOIN principal p ON p.id=m.principal_id
    WHERE m.project_id=$1
$$;
CREATE FUNCTION cd_request_members(pid bigint)
RETURNS TABLE(id bigint,display_name text,eligible boolean)
LANGUAGE sql STABLE AS $$
    SELECT m.id,p.display_name,p.active AND NOT p.is_admin
        AND grants_for(m.roles) @> ARRAY['release.view','release.create']
    FROM member m JOIN principal p ON p.id=m.principal_id
    WHERE m.project_id=$1
$$;
