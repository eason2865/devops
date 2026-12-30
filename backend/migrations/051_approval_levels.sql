-- The flattened directory remains the source of account validation and
-- display names. Matching its ordered IDs also excludes repeats across levels.
CREATE FUNCTION valid_approval_levels(levels jsonb, ids bigint[]) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE STRICT AS $$
DECLARE
    step jsonb;
    flat jsonb := '[]';
BEGIN
    IF jsonb_typeof(levels)<>'array' THEN RETURN false; END IF;
    IF jsonb_array_length(levels) NOT BETWEEN 2 AND 5 THEN RETURN false; END IF;
    FOR step IN SELECT value FROM jsonb_array_elements(levels) LOOP
        IF jsonb_typeof(step)<>'object' OR coalesce(step->>'mode','') NOT IN ('any','all')
            OR jsonb_typeof(step->'approver_ids') IS DISTINCT FROM 'array'
            OR step - ARRAY['mode','approver_ids'] <> '{}' THEN
            RETURN false;
        END IF;
        IF jsonb_array_length(step->'approver_ids') NOT BETWEEN 1 AND 20 THEN RETURN false; END IF;
        flat := flat || (step->'approver_ids');
    END LOOP;
    RETURN flat=to_jsonb(ids::text[]);
END;
$$;

ALTER TABLE project_environment
    ADD COLUMN approval_levels jsonb NOT NULL DEFAULT '[]',
    DROP CONSTRAINT environment_reviewers,
    ADD CONSTRAINT environment_reviewers CHECK (
        (approval_mode='project' AND cardinality(approver_ids)=0 AND approval_levels='[]')
        OR (approval_mode IN ('any','all') AND valid_approver_ids(approver_ids) AND approval_levels='[]')
        OR (approval_mode='sequential' AND valid_approver_ids(approver_ids)
            AND valid_approval_levels(approval_levels,approver_ids))
    );

ALTER TABLE release_plan ADD COLUMN approval_levels jsonb NOT NULL DEFAULT '[]';

-- approval_snapshot (050) has already locked the chosen environment and
-- validated every member. The applicant must never be a required voter.
CREATE FUNCTION snapshot_approval_levels() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.approval_levels := '[]';
    IF NEW.approval_mode='sequential' THEN
        SELECT approval_levels INTO STRICT NEW.approval_levels FROM project_environment
            WHERE project_id=NEW.project_id AND id=NEW.environment_id;
        IF EXISTS (SELECT FROM jsonb_array_elements(NEW.approval_levels) step
            WHERE step->'approver_ids' ? NEW.created_by::text
            AND (step->>'mode'='all' OR jsonb_array_length(step->'approver_ids')=1)) THEN
            RAISE EXCEPTION 'Approval impossible' USING ERRCODE='23514', CONSTRAINT='approvers_unavailable';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER approval_snapshot_levels BEFORE INSERT ON release_plan
    FOR EACH ROW EXECUTE FUNCTION snapshot_approval_levels();

-- Every actor belongs to exactly one level. Derive progress solely from
-- this release's frozen directory and approvals, never from live settings.
CREATE FUNCTION active_approval_level(levels jsonb, reviews jsonb) RETURNS jsonb
LANGUAGE sql IMMUTABLE STRICT AS $$
    WITH votes AS (
        SELECT ARRAY(SELECT value->>'reviewed_by' FROM jsonb_array_elements(reviews)
            WHERE value->>'decision'='approved') AS ids
    )
    SELECT step FROM jsonb_array_elements(levels) WITH ORDINALITY l(step,pos), votes
    WHERE CASE WHEN step->>'mode'='all'
        THEN NOT (to_jsonb(ids) @> (step->'approver_ids'))
        ELSE NOT (step->'approver_ids' ?| ids) END
    ORDER BY pos LIMIT 1
$$;

-- Runs after approval_vote (050) has validated and appended the new vote,
-- and before release_decision (049) checks the clock after all locks.
CREATE FUNCTION guard_approval_level() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    step jsonb := active_approval_level(OLD.approval_levels,OLD.reviews);
    required bigint[];
BEGIN
    IF step IS NULL OR NOT (step->'approver_ids' ? NEW.reviewed_by::text) THEN
        RAISE EXCEPTION 'Inactive approval level' USING ERRCODE='23514', CONSTRAINT='inactive_approval_level';
    END IF;
    IF NEW.status='rejected' THEN RETURN NEW; END IF;
    -- The current voter is locked by approval_vote. Revalidate every earlier
    -- approval and all mandatory peers, excluding unused alternatives.
    required := ARRAY(
        SELECT (value->>'reviewed_by')::bigint FROM jsonb_array_elements(OLD.reviews)
        UNION
        SELECT value::bigint FROM jsonb_array_elements_text(step->'approver_ids')
            WHERE step->>'mode'='all' AND value<>NEW.reviewed_by::text
    );
    IF cardinality(required)>0 THEN PERFORM require_approvers(OLD.project_id,required); END IF;
    IF active_approval_level(OLD.approval_levels,NEW.reviews) IS NOT NULL THEN
        NEW.status := 'pending';
        NEW.reviewed_by := NULL;
        NEW.reviewed_at := NULL;
        NEW.review_note := '';
        NEW.confirmed_strategy := NULL;
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER approval_vote_level BEFORE UPDATE OF status ON release_plan
    FOR EACH ROW WHEN (OLD.approval_mode='sequential' AND NEW.status IN ('approved','rejected'))
    EXECUTE FUNCTION guard_approval_level();

CREATE FUNCTION waiting_for_vote(pid bigint, mode text, approvers jsonb, reviews jsonb, actor bigint, levels jsonb)
RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT mode='project' OR (
        approvers @> jsonb_build_array(jsonb_build_object('id',actor::text))
        AND NOT reviews @> jsonb_build_array(jsonb_build_object('reviewed_by',actor::text))
        AND (mode<>'sequential' OR active_approval_level(levels,reviews)->'approver_ids' ? actor::text)
        AND EXISTS(SELECT 1 FROM eligible_approvers(pid) WHERE id=actor))
$$;

-- Older inbox queries have no level snapshot. They can display ordinary
-- requests, but must not send notifications for future or completed levels.
CREATE OR REPLACE FUNCTION waiting_for_vote(pid bigint, mode text, approvers jsonb, reviews jsonb, actor bigint)
RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT mode<>'sequential' AND waiting_for_vote(pid,mode,approvers,reviews,actor,'[]')
$$;
