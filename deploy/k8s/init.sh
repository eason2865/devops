#!/bin/sh
set -eu
export LC_ALL=C PGCLIENTENCODING=UTF8
umask 077
unset PGHOSTADDR PGSERVICE
export PGCONNECT_TIMEOUT=3
host=db
if [ "${DEVOPS_DB_HOST+x}" = x ]; then
    host=$DEVOPS_DB_HOST
    label='[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?'
    case "$host" in
        *[!a-z0-9.-]*) valid=no ;;
        *[a-z]*) valid=yes ;;
        *) valid=no ;;
    esac
    if [ "$valid" != yes ] || [ "${#host}" -gt 253 ] ||
       ! printf '%s\n' "$host" | grep -Eq "^$label([.]$label)+$"; then
        echo 'DEVOPS_DB_HOST must be a lower-case DNS name without scheme or port' >&2
        exit 1
    fi
    export PGSSLMODE=verify-full PGSSLROOTCERT=/run/devops-db/ca.crt PGGSSENCMODE=disable
    [ -s "$PGSSLROOTCERT" ] || { echo "Missing database CA at $PGSSLROOTCERT" >&2; exit 1; }
fi

# Pin one ConfigMap revision. Hash the same private copies psql will execute.
source=/setup
if [ -d "$source/..data" ]; then source="$(readlink -f "$source/..data")"; fi
work=$(mktemp -d /work/schema.XXXXXX)
cd "$work"
cp "$source"/*.sql .

version=0
for file in *.sql; do
    version=$((version + 1))
    prefix=$(printf '%03d' "$version")
    case "$file" in
        *[!a-z0-9_.]*|*.*.*) echo "Invalid migration filename: $file" >&2; exit 1 ;;
        "$prefix"_[a-z]*.sql) ;;
        *) echo "Expected ${prefix}_name.sql, found $file" >&2; exit 1 ;;
    esac
    digest=$(sha256sum "$file")
    echo "INSERT INTO migration_plan VALUES ($version, '$file', '${digest%% *}');" >> plan.psql
    cat >> apply.psql <<SQL
SELECT $version > :applied AS pending \gset
\if :pending
\echo Applying $file
\ir $file
INSERT INTO schema_migrations(version, filename, sha256)
  SELECT * FROM migration_plan WHERE version=$version;
\endif
SQL
done
if [ "$version" -lt 57 ] || [ "$version" -gt 999 ]; then
    echo "Expected migrations 001 through at least 057, got $version files" >&2
    exit 1
fi
# The old installer had no ledger. Pin its original sorted file checksums.
sha256sum 00[1-9]_*.sql 01[0-2]_*.sql > baseline
baseline=$(sha256sum baseline)
if [ "${baseline%% *}" != 3c175da5b8880b4716abc8e315192c6eb57a241df91c7c49d6536fe5c5372e33 ]; then
    echo 'Migration 001-012 baseline mismatch' >&2
    exit 1
fi

PGPASSWORD=$(cat /run/secrets/db)
API_SECRET=$(cat /run/secrets/api)
WORKER_SECRET=$(cat /run/secrets/worker)
export PGPASSWORD API_SECRET WORKER_SECRET
psql -X -q -w -v ON_ERROR_STOP=1 -h "$host" -p 5432 -U postgres -d devops <<'SQL'
BEGIN;
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '90s';
SET LOCAL search_path = public;
SELECT pg_advisory_xact_lock(74261902);
SELECT to_regclass('schema_revision') IS NULL AS initialize,
       to_regclass('schema_migrations') IS NULL AS first_run,
       to_regclass('schema_revision') IS NOT NULL AS legacy \gset
\if :initialize
\getenv api_pass API_SECRET
\getenv worker_pass WORKER_SECRET
CREATE ROLE devops_api LOGIN PASSWORD :'api_pass';
CREATE ROLE devops_worker LOGIN PASSWORD :'worker_pass';
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE TABLE schema_revision(revision int primary key);
INSERT INTO schema_revision VALUES(1);
\endif

CREATE TEMP TABLE migration_plan(version int PRIMARY KEY, filename text, sha256 text) ON COMMIT DROP;
\ir plan.psql
\if :first_run
CREATE TABLE schema_migrations (
    version int PRIMARY KEY CHECK (version > 0),
    filename text UNIQUE NOT NULL,
    sha256 text NOT NULL CHECK (sha256 ~ '^[a-f0-9]{64}$'),
    recorded_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    adopted boolean NOT NULL DEFAULT false
);
\if :legacy
-- Verify legacy schema prerequisites. Grants below also require every original
-- table and sequence. Replay 012 once because it only normalizes existing data.
DO $$
BEGIN
    PERFORM auth_epoch FROM project LIMIT 0;
    PERFORM grants_for(roles) FROM member LIMIT 0;
    PERFORM finished_at, pipeline_version, stages, stage_status FROM build_run LIMIT 0;
    PERFORM version, stages FROM project_pipeline LIMIT 0;
    IF NOT EXISTS (SELECT FROM pg_trigger WHERE tgrelid='build_run'::regclass
                   AND tgname='finish_timestamp' AND tgenabled='O') THEN
        RAISE EXCEPTION 'Missing legacy build completion trigger';
    END IF;
END $$;
INSERT INTO schema_migrations(version,filename,sha256,adopted)
    SELECT *,true FROM migration_plan WHERE version <= 11 ORDER BY version;
\endif
\endif

DO $$
DECLARE drift text;
BEGIN
    IF (SELECT count(*)<>1 OR min(revision)<>1 FROM schema_revision) THEN
        RAISE EXCEPTION 'Unsupported schema revision';
    END IF;
    SELECT m.filename INTO drift FROM schema_migrations m LEFT JOIN migration_plan p USING(version)
      WHERE m.filename IS DISTINCT FROM p.filename OR m.sha256 IS DISTINCT FROM p.sha256
      ORDER BY m.version LIMIT 1;
    IF FOUND THEN RAISE EXCEPTION 'Missing or modified migration %', drift; END IF;
    IF (SELECT count(*) <> coalesce(max(version),0) FROM schema_migrations) THEN
        RAISE EXCEPTION 'Gap in applied migration history';
    END IF;
END $$;
SELECT coalesce(max(version),0) AS applied FROM schema_migrations \gset
\ir apply.psql

\if :initialize
INSERT INTO principal(display_name,is_admin) VALUES
 ('admin',true),('ops01',false),('dev01',false),('qa01',false);
\endif

-- Reconcile grants on every run, including legacy adoption and reinstalls.
GRANT SELECT ON schema_revision,schema_migrations,principal,member,build_run TO devops_api,devops_worker;
-- FOR SHARE requires an UPDATE privilege on at least one column.
GRANT UPDATE(display_name) ON principal TO devops_api,devops_worker;
GRANT UPDATE(version) ON member TO devops_worker;
GRANT UPDATE ON build_run TO devops_worker;
GRANT SELECT,INSERT,UPDATE,DELETE ON local_session,member,request_key TO devops_api;
GRANT SELECT,INSERT ON project TO devops_api;
GRANT SELECT(id) ON project TO devops_worker;
GRANT SELECT(project_id,run_id) ON release_plan,run_image TO devops_worker;
-- Limit project writes to the actual settings and optimistic version.
REVOKE UPDATE ON project FROM devops_api;
GRANT SELECT,INSERT,DELETE ON oidc_login TO devops_api;
GRANT UPDATE(name,settings_version,builds_paused) ON project TO devops_api;
GRANT SELECT,INSERT ON audit_event TO devops_api;
GRANT INSERT ON build_run TO devops_api;
GRANT SELECT,INSERT,UPDATE ON project_git TO devops_api;
GRANT SELECT,INSERT ON git_push,run_image TO devops_api;
GRANT UPDATE(status,reason,lease_until,source_lease_until,stage_status) ON build_run TO devops_api;
GRANT SELECT,INSERT,UPDATE(status,reviewed_by,reviewed_at,review_note,confirmed_strategy,closed_at,withdraw_reason) ON release_plan TO devops_api;
GRANT SELECT,INSERT ON release_batch TO devops_api;
GRANT USAGE ON SEQUENCE release_batch_id_seq TO devops_api;
GRANT SELECT,INSERT ON artifact_check,deployment_record,production_claim,staging_admission,notice_read TO devops_api;
GRANT SELECT ON local_source TO devops_api;
GRANT SELECT,DELETE ON pipeline_source TO devops_api;
GRANT SELECT,INSERT,UPDATE ON pipeline_source TO devops_worker;
GRANT SELECT ON named_pipeline,project_pipeline TO devops_worker;
GRANT SELECT ON ci_run_policy TO devops_worker;
GRANT SELECT,INSERT,UPDATE(member_ids,version) ON ci_run_policy,ci_edit_policy,cd_edit_policy,cd_request_policy TO devops_api;
GRANT UPDATE(source_request) ON named_pipeline TO devops_worker;
GRANT SELECT, UPDATE(lock_version) ON external_image_permit TO devops_api;
GRANT SELECT,INSERT,UPDATE ON project_variables TO devops_api;
GRANT SELECT,INSERT,UPDATE,DELETE ON project_repository TO devops_api;
GRANT USAGE ON SEQUENCE project_repository_id_seq TO devops_api;
GRANT SELECT,UPDATE(state,error,refs,lease_until,version) ON project_repository TO devops_worker;
GRANT UPDATE(repository_id,source_ref,source_repositories) ON local_source TO devops_worker;
GRANT SELECT,INSERT,UPDATE(kind,git_commit,archive_sha,extra_sources) ON local_source TO devops_worker;
GRANT SELECT,INSERT,UPDATE(withdrawn_at) ON announcement TO devops_api;
GRANT SELECT,INSERT,UPDATE(name,last_used_at,revoked_at) ON personal_token TO devops_api;
GRANT SELECT,INSERT,UPDATE(name,permissions,version) ON policy_role TO devops_api;
GRANT INSERT(display_name),UPDATE(active) ON principal TO devops_api;
GRANT SELECT ON policy_role TO devops_worker;
GRANT SELECT,INSERT,DELETE ON access_rule TO devops_api;
GRANT SELECT,INSERT,UPDATE ON named_pipeline,cd_pipeline,project_resource,project_environment TO devops_api;
GRANT SELECT,INSERT,UPDATE ON resource_probe TO devops_api;
GRANT USAGE ON SEQUENCE named_pipeline_id_seq,cd_pipeline_id_seq,project_resource_id_seq,project_environment_id_seq TO devops_api;
GRANT SELECT,INSERT,UPDATE(stages,version,stage_groups,stage_branches,group_names,task_options) ON project_pipeline TO devops_api;
GRANT SELECT ON build_run_log TO devops_api;
GRANT SELECT,INSERT,UPDATE ON build_run_log TO devops_worker;
GRANT SELECT ON build_test_report TO devops_api;
GRANT INSERT ON build_test_report TO devops_worker;
GRANT SELECT ON build_coverage_report TO devops_api;
GRANT INSERT,SELECT ON build_coverage_report TO devops_worker;
GRANT SELECT,INSERT,UPDATE(token_hash) ON console_login TO devops_api;
GRANT USAGE ON SEQUENCE principal_id_seq,project_id_seq,member_id_seq,audit_event_id_seq,
    build_run_id_seq,release_plan_id_seq,artifact_check_id_seq,deployment_record_id_seq,
    announcement_id_seq,personal_token_id_seq,access_rule_id_seq TO devops_api;
COMMIT;
SQL
