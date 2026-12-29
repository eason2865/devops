CREATE TABLE policy_role (
  code text PRIMARY KEY,
  name text NOT NULL UNIQUE,
  builtin boolean NOT NULL DEFAULT false,
  permissions text[] NOT NULL,
  version bigint NOT NULL DEFAULT 1
);
WITH baseline AS (
  SELECT ARRAY['members.view','pipeline.view','checks.view','release.view','deployments.view','monitor.view'] AS grants
)
INSERT INTO policy_role(code,name,builtin,permissions)
SELECT code,code,true,grants || extra FROM baseline CROSS JOIN (VALUES
 ('observer',ARRAY[]::text[]),
 ('maintainer',ARRAY['pipeline.edit','members.manage','announcement.manage']),
 ('developer',ARRAY['pipeline.run','pipeline.rerun','pipeline.cancel','artifact.download']),
 ('tester',ARRAY['checks.run','artifact.download']),
 ('publisher',ARRAY['release.create','release.download','deployments.report','artifact.download']),
 ('approver',ARRAY['release.approve'])
) AS defaults(code,extra);

CREATE FUNCTION grants_for(assigned text[]) RETURNS text[]
LANGUAGE sql STABLE AS $$
  SELECT ARRAY(SELECT DISTINCT permission FROM policy_role r,
    unnest(r.permissions) AS permission WHERE r.code=ANY(assigned) ORDER BY permission)
$$;
ALTER TABLE member DROP CONSTRAINT member_roles_check;
ALTER TABLE member ADD CONSTRAINT member_roles_check CHECK (cardinality(roles)>0);
