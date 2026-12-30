-- Empty directories preserve ordinary project permissions. A populated
-- directory narrows access, including for administrators.
ALTER TABLE project_environment
    ADD COLUMN publisher_ids bigint[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT environment_publishers CHECK (
        cardinality(publisher_ids)=0 OR valid_approver_ids(publisher_ids)
    );
ALTER TABLE release_plan ADD COLUMN publishers jsonb NOT NULL DEFAULT '[]';

CREATE FUNCTION eligible_publishers(pid bigint)
RETURNS TABLE(id bigint,display_name text,can_request boolean,can_deploy boolean)
LANGUAGE sql STABLE AS $$
    SELECT * FROM (
        SELECT p.id,p.display_name,
            p.is_admin OR grants_for(m.roles) @> ARRAY['release.view','release.create'] AS can_request,
            p.is_admin OR grants_for(m.roles) @> ARRAY['release.view','release.download',
                'deployments.view','deployments.report'] AS can_deploy
        FROM member m JOIN principal p ON p.id=m.principal_id
        WHERE m.project_id=$1 AND p.active
    ) candidate WHERE can_request OR can_deploy
$$;

-- Lock in the same order as require_approvers. Avoid waiting behind an
-- account, membership or role edit while holding the caller's own locks.
CREATE FUNCTION lock_publishers(pid bigint,ids bigint[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM principal p JOIN member m ON m.principal_id=p.id
        WHERE m.project_id=pid AND p.id=ANY(ids) ORDER BY p.id FOR SHARE OF p,m NOWAIT;
    PERFORM 1 FROM policy_role r WHERE r.code IN (
        SELECT unnest(roles) FROM member WHERE project_id=pid AND principal_id=ANY(ids)
    ) ORDER BY r.code FOR SHARE NOWAIT;
END;
$$;

CREATE FUNCTION require_publishers(pid bigint,ids bigint[],requester bigint DEFAULT NULL)
RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF cardinality(ids)=0 THEN RETURN; END IF;
    PERFORM lock_publishers(pid,ids);
    IF requester IS NOT NULL AND (NOT requester=ANY(ids) OR NOT EXISTS (
        SELECT FROM eligible_publishers(pid) WHERE id=requester AND can_request)) THEN
        RAISE EXCEPTION 'Request forbidden' USING ERRCODE='23514', CONSTRAINT='not_publisher';
    END IF;
    IF NOT (SELECT count(*)=cardinality(ids) AND bool_or(can_request) AND bool_or(can_deploy)
        FROM eligible_publishers(pid) WHERE id=ANY(ids)) THEN
        RAISE EXCEPTION 'Publishers unavailable' USING ERRCODE='23514', CONSTRAINT='publishers_unavailable';
    END IF;
END;
$$;

-- Context names and VM addresses are unique as entered, not by endpoint.
-- A local Kubernetes context without a pinned API server has no known origin.
CREATE FUNCTION publisher_origin(kind text,address text,server text) RETURNS text
LANGUAGE sql IMMUTABLE STRICT AS $$
    SELECT regexp_replace(CASE WHEN $1='vm' THEN 'vm:'||lower($2 COLLATE "C")
        ELSE regexp_replace(nullif(rtrim(lower($3 COLLATE "C"),'/?#'),''),':(0*443)?$','')
    END,'[.]+(:[0-9]+)?$','\1')
$$;

CREATE INDEX environment_coordinate ON project_environment(project_id,namespace,resource_id) WHERE enabled;
CREATE FUNCTION publisher_alias(pid bigint,rid bigint,ns text,restricted boolean,origin text)
RETURNS boolean LANGUAGE sql STABLE STRICT AS $$
    SELECT EXISTS (SELECT FROM project_environment e
        JOIN project_resource r ON r.project_id=e.project_id AND r.id=e.resource_id
        WHERE e.project_id=$1 AND e.namespace=$3 AND e.resource_id<>$2 AND e.enabled
        AND ($4 OR cardinality(e.publisher_ids)>0)
        AND publisher_origin(r.kind,r.address,r.api_server)=$5)
$$;

-- An alternate lane in the same namespace must not bypass a publisher
-- restriction. Preserve the existing same-lane rule for review-only policies.
CREATE OR REPLACE FUNCTION guard_environment_alias() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock('project_environment'::regclass::oid::int,hashint8(NEW.project_id));
    IF NOT NEW.enabled THEN RETURN NEW; END IF;
    IF EXISTS (SELECT FROM project_environment e
        WHERE e.project_id=NEW.project_id AND e.resource_id=NEW.resource_id
        AND e.namespace=NEW.namespace AND e.enabled AND e.id<>NEW.id
        AND (cardinality(e.publisher_ids)>0 OR cardinality(NEW.publisher_ids)>0
            OR (e.target=NEW.target AND (e.approval_mode<>'project' OR NEW.approval_mode<>'project'))))
        OR EXISTS (SELECT FROM project_resource r WHERE r.project_id=NEW.project_id AND r.id=NEW.resource_id
            AND publisher_alias(r.project_id,r.id,NEW.namespace,cardinality(NEW.publisher_ids)>0,
                publisher_origin(r.kind,r.address,r.api_server))) THEN
        RAISE EXCEPTION 'Conflicting environment access policy'
            USING ERRCODE='23514', CONSTRAINT='approval_conflict';
    END IF;
    RETURN NEW;
END;
$$;

-- Serialize resource identity changes with environment changes. Renaming
-- a resource or rotating credentials at the same endpoint is unaffected.
CREATE FUNCTION guard_publisher_origin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock('project_environment'::regclass::oid::int,hashint8(NEW.project_id));
    IF EXISTS (SELECT FROM project_environment e WHERE e.project_id=NEW.project_id
        AND e.resource_id=NEW.id AND e.enabled AND (cardinality(e.publisher_ids)>0 OR
            publisher_alias(NEW.project_id,NEW.id,e.namespace,false,
                publisher_origin(NEW.kind,NEW.address,NEW.api_server)))) THEN
        RAISE EXCEPTION 'Conflicting environment access policy'
            USING ERRCODE='23514', CONSTRAINT='approval_conflict';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER publisher_origin_change BEFORE UPDATE OF kind,address,api_server ON project_resource
    FOR EACH ROW WHEN (publisher_origin(OLD.kind,OLD.address,OLD.api_server)
        IS DISTINCT FROM publisher_origin(NEW.kind,NEW.address,NEW.api_server))
    EXECUTE FUNCTION guard_publisher_origin();

CREATE OR REPLACE FUNCTION default_target_open(pid bigint,lane text) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (SELECT FROM project_environment
        WHERE project_id=pid AND target=lane AND enabled
            AND (approval_mode<>'project' OR cardinality(publisher_ids)>0))
$$;

-- Check access before approval_snapshot evaluates self-review restrictions.
-- Freeze only the chosen environment, never the whole CD path.
CREATE FUNCTION snapshot_release_publishers() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    ids bigint[];
BEGIN
    NEW.publishers := '[]';
    IF NEW.environment_id IS NULL THEN RETURN NEW; END IF;
    SELECT publisher_ids INTO ids FROM project_environment WHERE project_id=NEW.project_id
        AND id=NEW.environment_id AND version=NEW.environment_version FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Environment changed' USING ERRCODE='23514', CONSTRAINT='review_environment_changed';
    END IF;
    IF cardinality(ids)=0 THEN RETURN NEW; END IF;
    PERFORM require_publishers(NEW.project_id,ids,NEW.created_by);
    NEW.publishers := environment_approvers(ids);
    RETURN NEW;
END;
$$;
CREATE TRIGGER approval_publishers BEFORE INSERT ON release_plan
    FOR EACH ROW EXECUTE FUNCTION snapshot_release_publishers();

CREATE FUNCTION require_release_publisher(pid bigint,rid bigint,actor bigint)
RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    directory jsonb;
BEGIN
    SELECT publishers INTO STRICT directory FROM release_plan WHERE project_id=pid AND id=rid;
    IF directory='[]' THEN RETURN; END IF;
    PERFORM lock_publishers(pid,ARRAY[actor]);
    IF NOT directory @> jsonb_build_array(jsonb_build_object('id',actor::text))
        OR NOT EXISTS (SELECT FROM eligible_publishers(pid) WHERE id=actor AND can_deploy) THEN
        RAISE EXCEPTION 'Deployment forbidden' USING ERRCODE='23514', CONSTRAINT='not_publisher';
    END IF;
END;
$$;

-- BEFORE also guards ON CONFLICT claim replays and older writers. Historical
-- records are immutable, so reading an existing receipt is unaffected.
CREATE FUNCTION guard_release_publisher() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM require_release_publisher(NEW.project_id,NEW.release_id,NEW.created_by);
    RETURN NEW;
END;
$$;
CREATE TRIGGER check_publisher BEFORE INSERT ON production_claim
    FOR EACH ROW EXECUTE FUNCTION guard_release_publisher();
CREATE TRIGGER check_publisher BEFORE INSERT ON deployment_record
    FOR EACH ROW EXECUTE FUNCTION guard_release_publisher();

-- Restricted staging requires the same actor to fetch the ZIP even without
-- a deployment window. An unbounded, unrestricted release needs no ticket.
CREATE OR REPLACE FUNCTION stamp_staging_admission() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM require_release_publisher(NEW.project_id,NEW.release_id,NEW.principal_id);
    SELECT coalesce(deployment_instant(deploy_from,deploy_until),clock_timestamp()) INTO NEW.admitted_at
        FROM release_plan WHERE project_id=NEW.project_id AND id=NEW.release_id
        AND target='staging' AND status='approved' AND (deploy_from IS NOT NULL OR publishers<>'[]');
    RETURN NEW;
END;
$$;

CREATE OR REPLACE FUNCTION guard_staging_receipt() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT FROM release_plan p
        WHERE p.id=NEW.release_id AND p.project_id=NEW.project_id
        AND p.target='staging' AND (p.deploy_from IS NOT NULL OR p.publishers<>'[]'))
        AND NOT EXISTS (SELECT FROM staging_admission a
        WHERE a.release_id=NEW.release_id AND a.project_id=NEW.project_id
        AND a.principal_id=NEW.created_by) THEN
        RAISE EXCEPTION 'Staging download required' USING ERRCODE='23514', CONSTRAINT='admission_required';
    END IF;
    RETURN NEW;
END;
$$;
