"""Back up the bundled PostgreSQL database and optionally the local delivery state."""
import argparse
from contextlib import contextmanager, ExitStack, nullcontext
from datetime import datetime, timezone
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import tarfile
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

# The local installation has a single database and delivery PVC. Capture a
# quiet interval without locking business tables during a long volume copy.
DELIVERY_STATE = """
SELECT EXISTS(SELECT FROM build_run WHERE status IN ('pending','running') OR bundle_status='pending')
    OR EXISTS(SELECT FROM project_repository WHERE state='pending'),
    (SELECT count(*) FROM build_run),
    (SELECT count(*) FROM build_run WHERE bundle_status='purged'),
    (SELECT count(*) FROM production_claim),
    (SELECT count(*) FROM deployment_record),
    (SELECT count(*) FROM schema_migrations),
    (SELECT encode(sha256(convert_to(coalesce(string_agg(s::text, ',' ORDER BY project_id),''),'UTF8')),'hex')
       FROM local_source s)
"""


def quiet_state(sql):
    query = DELIVERY_STATE
    # Operators also run this prior to installing migration 038.
    tables = subprocess.check_output([*sql, '-c', """SELECT relname FROM pg_class
        WHERE relnamespace='public'::regnamespace AND relname IN ('pipeline_source','staging_admission')"""],
        text=True, timeout=30).splitlines()
    if 'pipeline_source' in tables:
        query += """, (SELECT encode(sha256(convert_to(coalesce(string_agg(s::text, ',' ORDER BY project_id,pipeline_id),''),'UTF8')),'hex')
                         FROM pipeline_source s)"""
    if 'staging_admission' in tables:
        query += ", (SELECT count(*) FROM staging_admission)"
    value = subprocess.check_output([*sql, '-c', query], text=True, timeout=30)
    if not value.startswith('f|'):
        raise RuntimeError('Drain builds, Git synchronization and bundle cleanup before backing up delivery')
    return value


@contextmanager
def guard_delivery(sql):
    local = kube.ROOT / '.local'
    with ExitStack() as locks:
        paths = [kube.STATE / 'deploy.lock', kube.STATE / 'promote.lock',
                 local / 'delivery/runner.lock', local / 'production/publish.lock',
                 *(local / 'delivery').glob('github-*.lock')]
        for path in paths:
            if path.parent.exists():
                lock = locks.enter_context(path.open('a'))
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        before = quiet_state(sql)
        yield
        if quiet_state(sql) != before:
            raise RuntimeError('Delivery state changed during backup. Pause writers and retry.')


def copy_volume(folder):
    # Reuse the installed, digest-pinned PostgreSQL image for tar. The
    # scratch Worker has no shell. No additional credentials are mounted.
    image = kube.kubectl('get', 'pod/db-0', '-o', 'jsonpath={.spec.containers[0].image}')
    if not re.fullmatch('postgres@sha256:[0-9a-f]{64}', image):
        raise ValueError('Expected a digest-pinned local database image')
    pod = {
        'apiVersion': 'v1', 'kind': 'Pod', 'metadata': {'generateName': 'devops-backup-'},
        'spec': {
            'automountServiceAccountToken': False, 'restartPolicy': 'Never',
            'terminationGracePeriodSeconds': 1, 'activeDeadlineSeconds': 3720,
            'volumes': [{'name': 'data', 'persistentVolumeClaim': {
                'claimName': 'devops-delivery', 'readOnly': True}}],
            'containers': [{
                'name': 'reader', 'image': image, 'imagePullPolicy': 'Never',
                'command': ['sleep', '3700'],
                'volumeMounts': [{'name': 'data', 'mountPath': '/delivery', 'readOnly': True}],
                'securityContext': {
                    'runAsNonRoot': True, 'runAsUser': 65532, 'runAsGroup': 65532,
                    'readOnlyRootFilesystem': True, 'allowPrivilegeEscalation': False,
                    'capabilities': {'drop': ['ALL']}, 'seccompProfile': {'type': 'RuntimeDefault'},
                },
            }],
        },
    }
    resource = kube.kubectl('create', '-f', '-', '-o', 'name', data=json.dumps(pod))
    try:
        kube.kubectl('wait', '--for=condition=Ready', resource, '--timeout=60s', timeout=75)
        with (folder / 'delivery.tar').open('xb') as stream:
            subprocess.run([*kube.KUBE, 'exec', resource, '--', 'tar', '-C', '/delivery', '-cf', '-', '.'],
                           stdout=stream, timeout=3600, check=True)
    finally:
        kube.kubectl('delete', resource, '--ignore-not-found', '--wait=false')


def local_archive(source, path):
    def regular(item):
        if not (item.isdir() or item.isreg()):
            raise ValueError('Unexpected link or special file in operator data')
        return item

    with tarfile.open(path, 'x:') as archive:
        if source.is_symlink():
            raise ValueError('Expected an operator directory, not a symbolic link')
        if source.exists():
            if not source.is_dir():
                raise ValueError('Expected an operator directory')
            archive.add(source, arcname='.', filter=regular)


def archive_database(command, query, folder):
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


def backup(*, include_delivery=False):
    if 'DEVOPS_CLUSTER_CONFIG' in os.environ:
        raise ValueError('Use the backup facility of your external PostgreSQL provider')
    kube.kubectl('get', 'namespace', kube.PROJECT)
    kube.check_local()
    parent = kube.STATE / 'backups'
    parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    command = [*kube.KUBE, 'exec', 'db-0', '--']
    sql = command + ['psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'devops']
    query = sql + ['-c', ROLES]
    with tempfile.TemporaryDirectory(dir=parent, prefix='.partial-') as tmp:
        folder = Path(tmp)
        with guard_delivery(sql) if include_delivery else nullcontext():
            archive_database(command, query, folder)
            files = [folder / 'database.dump', folder / 'roles.sql']
            if include_delivery:
                copy_volume(folder)
                local = kube.ROOT / '.local'
                local_archive(local / 'delivery', folder / 'operator.tar')
                local_archive(local / 'production/claims', folder / 'claims.tar')
                files.extend(folder / name for name in ('delivery.tar', 'operator.tar', 'claims.tar'))
        with (folder / 'SHA256SUMS').open('x') as sums:
            for path in files:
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
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--include-delivery', action='store_true',
                        help='Also capture the local PVC, delivery records and production claim IDs. Pause writers first.')
    print(backup(**vars(parser.parse_args())))
