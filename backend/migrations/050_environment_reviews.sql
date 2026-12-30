-- Designated reviewers must be explicit members of the project. A global
-- administrator may review a protected environment only when named.
CREATE FUNCTION eligible_approvers(project bigint) RETURNS TABLE(id bigint, display_name text)
LANGUAGE sql STABLE AS $$
    SELECT p.id,p.display_name
    FROM member m JOIN principal p ON p.id=m.principal_id
    WHERE m.project_id=$1 AND p.active
      AND (p.is_admin OR grants_for(m.roles) @> ARRAY['release.view','release.approve'])
$$;

CREATE FUNCTION environment_approvers(ids bigint[]) RETURNS jsonb
LANGUAGE sql STABLE AS $$
    SELECT coalesce(jsonb_agg(jsonb_build_object('id',p.id::text,'display_name',p.display_name)
        ORDER BY x.pos),'[]'::jsonb)
    FROM unnest(ids) WITH ORDINALITY x(uid,pos) JOIN principal p ON p.id=x.uid
$$;

CREATE FUNCTION valid_approver_ids(ids bigint[]) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT array_ndims(ids)=1 AND cardinality(ids) BETWEEN 1 AND 20
        AND cardinality(ids)=(SELECT count(DISTINCT id) FROM unnest(ids) id WHERE id>0)
$$;

ALTER TABLE project_environment
    ADD COLUMN approval_mode text NOT NULL DEFAULT 'project',
    ADD COLUMN approver_ids bigint[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT environment_reviewers CHECK (
        (approval_mode='project' AND cardinality(approver_ids)=0)
        OR (approval_mode IN ('any','all') AND valid_approver_ids(approver_ids))
    );

-- A resource is unique by project, kind and address (027). Legacy aliases
-- may coexist until one enables a designated policy. Serialize environment
-- edits with default releases in this schema only, including older APIs.
CREATE FUNCTION guard_environment_alias() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock('project_environment'::regclass::oid::int,hashint8(NEW.project_id));
    IF NEW.enabled AND EXISTS (SELECT FROM project_environment e
        WHERE e.project_id=NEW.project_id AND e.resource_id=NEW.resource_id
        AND e.target=NEW.target AND e.namespace=NEW.namespace
        AND e.enabled AND e.id<>NEW.id
        AND (e.approval_mode<>'project' OR NEW.approval_mode<>'project')) THEN
        RAISE EXCEPTION 'Conflicting environment approval policy'
            USING ERRCODE='23514', CONSTRAINT='approval_conflict';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER approval_alias BEFORE INSERT OR UPDATE ON project_environment
    FOR EACH ROW EXECUTE FUNCTION guard_environment_alias();

-- Preserve names and votes independently of changes to project membership,
-- and leave cd_path unchanged for promotion checks against older plans.
ALTER TABLE release_plan
    ADD COLUMN approval_mode text NOT NULL DEFAULT 'project',
    ADD COLUMN approvers jsonb NOT NULL DEFAULT '[]',
    ADD COLUMN reviews jsonb NOT NULL DEFAULT '[]';

-- Single decisions already use release_reviewer. Only multi-vote plans
-- need another index for earlier reviewers' deployment notifications.
CREATE INDEX release_co_reviewers ON release_plan USING gin(jsonb_path_query_array(reviews,'$[*].reviewed_by'))
    WHERE jsonb_array_length(reviews)>1;

-- Keep the eligibility check valid through commit, even if an administrator
-- is changing the grants of an earlier voter as the last vote arrives.
-- The request already holds its own principal/member locks. Never wait
-- here behind a concurrent member change or account deactivation.
CREATE FUNCTION require_approvers(pid bigint, ids bigint[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM principal p JOIN member m ON m.principal_id=p.id
        WHERE m.project_id=pid AND p.id=ANY(ids) ORDER BY p.id FOR SHARE OF p,m NOWAIT;
    PERFORM 1 FROM policy_role r WHERE r.code IN (
        SELECT unnest(roles) FROM member WHERE project_id=pid AND principal_id=ANY(ids)
    ) ORDER BY r.code FOR SHARE NOWAIT;
    IF (SELECT count(*) FROM eligible_approvers(pid) WHERE id=ANY(ids))<>cardinality(ids) THEN
        RAISE EXCEPTION 'Approver unavailable' USING ERRCODE='23514', CONSTRAINT='approvers_unavailable';
    END IF;
END;
$$;

-- The default pipeline has no coordinates. Once a project protects any
-- enabled destination in that lane, new work must name the destination.
CREATE FUNCTION default_target_open(pid bigint, lane text) RETURNS boolean
LANGUAGE sql STABLE AS $$
    SELECT NOT EXISTS (SELECT 1 FROM project_environment
        WHERE project_id=pid AND target=lane AND enabled AND approval_mode<>'project')
$$;

CREATE FUNCTION require_default_target(pid bigint, lane text) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    -- Serialize with environment edits. Refresh the snapshot after the lock.
    IF NOT pg_try_advisory_xact_lock_shared('project_environment'::regclass::oid::int,hashint8(pid)) THEN
        RAISE EXCEPTION 'Environment busy' USING ERRCODE='55P03';
    END IF;
    IF NOT default_target_open(pid,lane) THEN
        RAISE EXCEPTION 'Choose a named pipeline' USING ERRCODE='23514', CONSTRAINT='protected_target';
    END IF;
END;
$$;

CREATE FUNCTION guard_default_claim() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM release_plan WHERE project_id=NEW.project_id
        AND id=NEW.release_id AND cd_id IS NULL) THEN
        PERFORM require_default_target(NEW.project_id,'production');
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER approval_claim BEFORE INSERT ON production_claim
    FOR EACH ROW WHEN (NOT NEW.recovery_only) EXECUTE FUNCTION guard_default_claim();

CREATE FUNCTION snapshot_release_approvers() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    ids bigint[];
BEGIN
    NEW.approval_mode := 'project';
    NEW.approvers := '[]';
    NEW.reviews := '[]';
    IF NEW.environment_id IS NULL THEN
        PERFORM require_default_target(NEW.project_id,NEW.target);
        RETURN NEW;
    END IF;
    SELECT approval_mode,approver_ids INTO NEW.approval_mode,ids FROM project_environment
        WHERE project_id=NEW.project_id AND id=NEW.environment_id AND version=NEW.environment_version FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Environment changed' USING ERRCODE='23514', CONSTRAINT='review_environment_changed';
    END IF;
    IF NEW.approval_mode<>'project' THEN
        IF NEW.status<>'pending' OR (NEW.created_by=ANY(ids) AND (NEW.approval_mode='all' OR cardinality(ids)=1)) THEN
            RAISE EXCEPTION 'Approval impossible' USING ERRCODE='23514', CONSTRAINT='approvers_unavailable';
        END IF;
        PERFORM require_approvers(NEW.project_id,ids);
        NEW.approvers := environment_approvers(ids);
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER approval_snapshot BEFORE INSERT ON release_plan
    FOR EACH ROW EXECUTE FUNCTION snapshot_release_approvers();

-- Use the existing decision columns for the final vote. A pending vote
-- cannot authorize a deployment, even if submitted through an older API.
CREATE FUNCTION record_release_vote() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    ids bigint[];
BEGIN
    IF OLD.cd_id IS NULL THEN
        PERFORM require_default_target(OLD.project_id,OLD.target);
        RETURN NEW;
    END IF;
    IF NEW.reviewed_by IS NULL OR NEW.reviewed_by=OLD.created_by OR NOT
       OLD.approvers @> jsonb_build_array(jsonb_build_object('id',NEW.reviewed_by::text)) THEN
        RAISE EXCEPTION 'Reviewer not designated' USING ERRCODE='23514', CONSTRAINT='not_designated';
    END IF;
    IF OLD.reviews @> jsonb_build_array(jsonb_build_object('reviewed_by',NEW.reviewed_by::text)) THEN
        RAISE EXCEPTION 'Already voted' USING ERRCODE='23514', CONSTRAINT='already_voted';
    END IF;
    IF NEW.review_note IS NULL OR char_length(btrim(NEW.review_note)) NOT BETWEEN 1 AND 500 THEN
        RAISE EXCEPTION 'Invalid vote' USING ERRCODE='23514', CONSTRAINT='release_review';
    END IF;
    IF NEW.status='approved' AND OLD.rollout_strategy IN ('rolling','helm')
       AND NEW.confirmed_strategy IS DISTINCT FROM OLD.rollout_strategy THEN
        RAISE EXCEPTION 'Strategy not confirmed' USING ERRCODE='23514', CONSTRAINT='release_plan_confirmation';
    END IF;
    IF OLD.approval_mode='all' AND NEW.status='approved' THEN
        ids := ARRAY(SELECT (value->>'id')::bigint FROM jsonb_array_elements(OLD.approvers));
    ELSE
        ids := ARRAY[NEW.reviewed_by];
    END IF;
    PERFORM require_approvers(OLD.project_id,ids);
    NEW.reviewed_at := clock_timestamp();
    NEW.reviews := OLD.reviews || jsonb_build_array(jsonb_build_object(
        'reviewed_by',NEW.reviewed_by::text,'reviewed_at',NEW.reviewed_at,
        'decision',NEW.status,'note',NEW.review_note));
    IF OLD.approval_mode='all' AND NEW.status='approved'
       AND jsonb_array_length(NEW.reviews)<cardinality(ids) THEN
        NEW.status := 'pending';
        NEW.reviewed_by := NULL;
        NEW.reviewed_at := NULL;
        NEW.review_note := '';
        NEW.confirmed_strategy := NULL;
    END IF;
    RETURN NEW;
END;
$$;

-- Runs before release_decision, so it checks the deadline after all locks,
-- including for a vote that keeps the application pending.
CREATE TRIGGER approval_vote BEFORE UPDATE OF status ON release_plan
    FOR EACH ROW WHEN ((OLD.cd_id IS NULL AND NEW.status='approved')
        OR (OLD.approval_mode<>'project' AND NEW.status IN ('approved','rejected')))
    EXECUTE FUNCTION record_release_vote();

CREATE FUNCTION waiting_for_vote(pid bigint, mode text, approvers jsonb, reviews jsonb, actor bigint)
RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT mode='project' OR (
        approvers @> jsonb_build_array(jsonb_build_object('id',actor::text))
        AND NOT reviews @> jsonb_build_array(jsonb_build_object('reviewed_by',actor::text))
        AND EXISTS(SELECT 1 FROM eligible_approvers(pid) WHERE id=actor))
$$;
