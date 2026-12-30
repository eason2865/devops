-- Only approval is time-limited. A completed review and its deployment
-- permissions are unchanged after the original deadline.
ALTER TABLE release_plan
    DROP CONSTRAINT release_plan_status_check,
    DROP CONSTRAINT release_plan_check1,
    ADD COLUMN approval_deadline timestamptz,
    ADD COLUMN closed_at timestamptz,
    ADD COLUMN withdraw_reason text,
    ADD CONSTRAINT release_deadline CHECK (
        approval_deadline IS NULL OR
        approval_deadline BETWEEN created_at + interval '1 minute' AND created_at + interval '43200 minutes'
    ),
    ADD CONSTRAINT release_review CHECK (
        (status IN ('pending','withdrawn','expired') AND reviewed_by IS NULL AND reviewed_at IS NULL AND review_note='')
        OR (status IN ('approved','rejected') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL
            AND char_length(review_note) BETWEEN 1 AND 500
            AND (approval_deadline IS NULL OR reviewed_at<approval_deadline))
    ),
    ADD CONSTRAINT release_closure CHECK (
        (status IN ('pending','approved','rejected') AND closed_at IS NULL AND withdraw_reason IS NULL)
        OR (status='withdrawn' AND closed_at IS NOT NULL AND withdraw_reason IS NOT NULL
            AND char_length(btrim(withdraw_reason)) BETWEEN 1 AND 500
            AND (approval_deadline IS NULL OR closed_at<approval_deadline))
        OR (status='expired' AND closed_at IS NOT NULL AND approval_deadline IS NOT NULL
            AND closed_at=approval_deadline AND withdraw_reason IS NULL)
    );

-- All reads of a page (including its unseen count) use one database instant.
CREATE FUNCTION release_status(state text, deadline timestamptz) RETURNS text
LANGUAGE sql STABLE PARALLEL SAFE AS $$
    SELECT CASE WHEN state='pending' AND deadline<=statement_timestamp() THEN 'expired' ELSE state END
$$;

-- Decisions can wait on CD, permit or quality locks. Check the clock after
-- acquiring the row, including for an older API using only status='pending'.
CREATE FUNCTION guard_release_decision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status<>'pending' OR
       (NEW.status='expired') <> (OLD.approval_deadline IS NOT NULL AND OLD.approval_deadline<=clock_timestamp()) THEN
        RAISE EXCEPTION 'Release request is closed' USING ERRCODE='23514', CONSTRAINT='release_closed';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER release_decision BEFORE UPDATE OF status ON release_plan
    FOR EACH ROW EXECUTE FUNCTION guard_release_decision();

-- Materialize only the expired reservation being reused. The three unique
-- indexes from 031 and 035 still arbitrate simultaneous requests.
CREATE FUNCTION free_expired_release() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE release_plan SET status='expired',closed_at=approval_deadline
    WHERE id IN (
        SELECT id FROM release_plan WHERE project_id=NEW.project_id AND status='pending'
        AND approval_deadline<=statement_timestamp()
        AND environment_id IS NOT DISTINCT FROM NEW.environment_id
        AND (NEW.environment_id IS NOT NULL OR target=NEW.target)
        AND (run_id=NEW.run_id OR (run_id IS NULL AND NEW.run_id IS NULL AND image=NEW.image))
        -- A reviewer may already hold this row while waiting for an
        -- artifact lock. Never wait here with those locks in reverse order.
        FOR UPDATE NOWAIT
    );
    RETURN NEW;
END;
$$;
CREATE TRIGGER release_expiration BEFORE INSERT ON release_plan
    FOR EACH ROW WHEN (NEW.status='pending') EXECUTE FUNCTION free_expired_release();
