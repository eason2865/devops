#!/usr/bin/env python3
"""Admit an independently verified OCI digest to one production CD revision."""
import argparse
import pwd
import os
from pathlib import Path
import re
import subprocess

from kube import KUBE

# The DB role performing this action is separate from the API and Worker.
# Record the operator identity as well as the authenticated database account.
GRANT = """
WITH destination AS (
    SELECT c.project_id,c.id,c.version,e.id AS environment,e.version AS revision
    FROM cd_pipeline c JOIN project_environment e ON c.project_id=e.project_id AND e.id=c.environment_id
    JOIN project_resource r ON r.project_id=e.project_id AND r.id=e.resource_id
    WHERE c.project_id=:'project' AND c.id=:'cd' AND c.version=:'cd_version'
      AND e.version=:'environment_version' AND cardinality(c.prerequisite_ids)=0 AND c.enabled AND e.enabled AND r.enabled
      AND e.target='production' AND r.kind='kubernetes' FOR SHARE OF c,e,r
)
INSERT INTO external_image_permit(project_id,cd_id,cd_version,environment_id,environment_version,
                                  image,evidence,issued_by,expires_at)
SELECT project_id,id,version,environment,revision,:'image',:'evidence',session_user||'/'||:'actor',
       now() + make_interval(hours=>:'hours'::int)
FROM destination RETURNING id,cd_id,image,expires_at;
"""
REVOKE = """
UPDATE external_image_permit
SET revoked_at=clock_timestamp(),revoked_by=session_user||'/'||:'actor'
WHERE project_id=:'project' AND id=:'permit' AND revoked_at IS NULL
RETURNING id,cd_id,image,revoked_at;
"""


def positive(s):
    if not re.fullmatch(r'[1-9][0-9]{0,18}', s) or int(s) > 2**63-1:
        raise argparse.ArgumentTypeError('Positive integer required')
    return int(s)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--host', help='External PostgreSQL DNS name. Omit for docker-desktop.')
    parser.add_argument('--ca', type=Path)
    parser.add_argument('--passfile', type=Path, help='Private PostgreSQL password file')
    parser.add_argument('--user', default='postgres')
    commands = parser.add_subparsers(dest='action', required=True)
    grant = commands.add_parser('grant')
    grant.add_argument('project', type=positive)
    grant.add_argument('cd', type=positive)
    grant.add_argument('image')
    grant.add_argument('--cd-version', type=positive, required=True)
    grant.add_argument('--environment-version', type=positive, required=True)
    grant.add_argument('--hours', type=positive, default=24)
    grant.add_argument('--evidence', required=True, help='Non-sensitive provenance verification reference')
    revoke = commands.add_parser('revoke')
    revoke.add_argument('project', type=positive)
    revoke.add_argument('permit', type=positive)
    args = parser.parse_args()
    env = {k: v for k, v in os.environ.items() if not k.startswith('PG')}
    if args.host is not None:
        if (not re.fullmatch(r'(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?', args.host)
                or not re.fullmatch(r'[A-Za-z_][A-Za-z0-9_-]{0,62}', args.user)
                or len(args.host) > 253 or not args.ca or not args.ca.is_file() or not args.passfile
                or not args.passfile.is_file() or args.passfile.stat().st_mode & 0o077):
            parser.error('Expected an external DNS host, CA and private password file')
        env.update(PGSSLMODE='verify-full', PGGSSENCMODE='disable', PGSSLROOTCERT=str(args.ca.resolve()),
                   PGPASSFILE=str(args.passfile.resolve()), PGCONNECT_TIMEOUT='3')
        cmd = ['psql', '-h', args.host]
    else:
        if args.ca or args.passfile or args.user != 'postgres':
            parser.error('Set --host when using external credentials')
        cmd = [*KUBE, 'exec', '-i', 'db-0', '--', 'psql']
    cmd += ['-X', '-w', '-qAt', '-v', 'ON_ERROR_STOP=1', '-U', args.user, '-p', '5432', '-d', 'devops']
    values = dict(project=args.project, actor=pwd.getpwuid(os.getuid()).pw_name)
    if args.action == 'grant':
        if (len(args.image) > 512 or not re.fullmatch(r'[a-z0-9/._:-]+@sha256:[a-f0-9]{64}', args.image)
                or args.hours > 720 or not 1 <= len(args.evidence.strip()) <= 240 or not args.evidence.isprintable()):
            parser.error('Expected a digest reference, evidence and 1 to 720 hours')
        values.update(cd=args.cd, cd_version=args.cd_version, environment_version=args.environment_version,
                      image=args.image, evidence=args.evidence.strip(), hours=args.hours)
    else:
        values.update(permit=args.permit)
    for key, value in values.items():
        cmd.extend(['-v', f'{key}={value}'])
    sql = GRANT if args.action == 'grant' else REVOKE
    out = subprocess.run(cmd, input="SET lock_timeout='5s';\n" + sql, env=env, text=True,
                         stdout=subprocess.PIPE, check=True, timeout=20)
    if not out.stdout.strip():
        raise SystemExit('No change. Check project, active CD and environment versions or permit ID.')
    print(out.stdout.strip())


if __name__ == '__main__':
    main()
