#!/bin/sh
set -eu
export PGPASSWORD="$(cat /run/secrets/db)"
export API_SECRET="$(cat /run/secrets/api)" WORKER_SECRET="$(cat /run/secrets/worker)"
psql -X -v ON_ERROR_STOP=1 -h db -U postgres -d devops <<'SQL'
BEGIN;
SELECT pg_advisory_xact_lock(74261902);
SELECT to_regclass('public.schema_revision') IS NULL AS initialize \gset
\if :initialize
\getenv api_pass API_SECRET
\getenv worker_pass WORKER_SECRET
CREATE ROLE devops_api LOGIN PASSWORD :'api_pass';
CREATE ROLE devops_worker LOGIN PASSWORD :'worker_pass';
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
\i /setup/schema.sql
\i /setup/build.sql
CREATE TABLE schema_revision(revision int primary key);
INSERT INTO schema_revision VALUES(1);
INSERT INTO principal(display_name,is_admin) VALUES
 ('管理员',true),('项目维护者',false),('开发者',false),('测试人员',false);
GRANT SELECT ON schema_revision,principal,member,build_run TO devops_api,devops_worker;
-- FOR SHARE requires an UPDATE privilege on at least one column.
GRANT UPDATE(display_name) ON principal TO devops_api,devops_worker;
GRANT UPDATE(version) ON member TO devops_worker;
GRANT UPDATE ON build_run TO devops_worker;
GRANT SELECT,INSERT,UPDATE,DELETE ON local_session,member,request_key TO devops_api;
GRANT SELECT,INSERT,UPDATE ON project TO devops_api;
GRANT INSERT ON audit_event,build_run TO devops_api;
GRANT UPDATE(status,reason,lease_until) ON build_run TO devops_api;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public TO devops_api;
\endif
SELECT 1/(count(*)=1 AND min(revision)=1)::int FROM schema_revision;
COMMIT;
SQL
