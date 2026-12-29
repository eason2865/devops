"""Back up the bundled PostgreSQL database with its role dependencies."""
from datetime import datetime, timezone
import hashlib
import os
from pathlib import Path
import subprocess
import tempfile

import kube

# pg_dump includes grants but no global roles. Recreate only referenced role
# names, never their passwords, memberships or cluster-wide privileges.
ROLES = """
SELECT DISTINCT format('CREATE ROLE %I NOLOGIN;', rolname)
  FROM pg_shdepend JOIN pg_roles ON refobjid=oid
 WHERE dbid=(SELECT oid FROM pg_database WHERE datname=current_database())
   AND refclassid='pg_authid'::regclass AND rolname<>'postgres'
   AND left(rolname,3)<>'pg_' ORDER BY 1
"""


def backup():
    if 'DEVOPS_CLUSTER_CONFIG' in os.environ:
        raise ValueError('Use the backup facility of your external PostgreSQL provider')
    kube.kubectl('get', 'namespace', kube.PROJECT)
    kube.check_local()
    parent = kube.STATE / 'backups'
    parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    command = [*kube.KUBE, 'exec', 'db-0', '--']
    query = command + ['psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'devops', '-c', ROLES]
    with tempfile.TemporaryDirectory(dir=parent, prefix='.partial-') as tmp:
        folder = Path(tmp)
        roles = subprocess.check_output(query, timeout=30)
        (folder / 'roles.sql').write_bytes(roles)
        archive = folder / 'database.dump'
        with archive.open('xb') as stream:
            subprocess.run(command + ['pg_dump', '-U', 'postgres', '-d', 'devops', '-Fc'],
                           stdout=stream, check=True, timeout=3600)
        if subprocess.check_output(query, timeout=30) != roles:
            raise RuntimeError('Role dependencies changed during backup. Repeat after the change.')
        with archive.open('rb') as stream:
            subprocess.run([*kube.KUBE, 'exec', '-i', 'db-0', '--', 'pg_restore', '--exit-on-error', '--file=/dev/null'],
                           stdin=stream, stdout=subprocess.DEVNULL, check=True, timeout=120)
        with (folder / 'SHA256SUMS').open('x') as sums:
            for path in [archive, folder / 'roles.sql']:
                digest = hashlib.sha256()
                with path.open('rb') as stream:
                    while block := stream.read(1024 * 1024):
                        digest.update(block)
                print(f'{digest.hexdigest()}  {path.name}', file=sums)
        stamp = datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%SZ')
        target = parent / folder.name.replace('.partial-', f'devops-{stamp}-')
        folder.rename(target)
        return target


if __name__ == '__main__':
    os.umask(0o077)
    print(backup())
