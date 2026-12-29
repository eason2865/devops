CREATE TABLE announcement (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id bigint REFERENCES project,
    created_by bigint NOT NULL REFERENCES principal,
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 100),
    body text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
    withdrawn_at timestamptz
);
CREATE INDEX active_announcements ON announcement(project_id,id DESC) WHERE withdrawn_at IS NULL;

-- Notifications are projections of live, permission-filtered data. Store only
-- per-account receipts; reading a notification never updates its source.
CREATE TABLE notice_read (
    principal_id bigint NOT NULL REFERENCES principal,
    notice_key text NOT NULL,
    read_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (principal_id,notice_key)
);
ALTER TABLE build_run ADD COLUMN finished_at timestamptz;
CREATE FUNCTION stamp_run_finish() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.finished_at := clock_timestamp();
    RETURN NEW;
END;
$$;
CREATE TRIGGER finish_timestamp BEFORE UPDATE OF status ON build_run
FOR EACH ROW WHEN (NEW.status IN ('succeeded','failed','canceled') AND OLD.status IS DISTINCT FROM NEW.status)
EXECUTE FUNCTION stamp_run_finish();
CREATE INDEX personal_build_results ON build_run(created_by,project_id)
    WHERE status IN ('succeeded','failed');
