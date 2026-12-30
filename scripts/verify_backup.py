"""Restore a trusted local database backup into a disposable, offline PostgreSQL."""
import argparse
import hashlib
from pathlib import Path
import subprocess
import time

from kube import ROOT


def sha(path):
    digest = hashlib.sha256()
    with path.open('rb') as stream:
        while block := stream.read(1 << 20):
            digest.update(block)
    return digest.hexdigest()


def validate(directory):
    files = ['roles.sql', 'database.dump']
    manifest = directory / 'SHA256SUMS'
    if any((directory / name).is_symlink() or not (directory / name).is_file()
           for name in files + [manifest.name]):
        raise ValueError('Expected regular backup files and SHA256SUMS')
    checks = manifest.read_text().splitlines()
    for name in files:
        if checks.count(sha(directory / name) + '  ' + name) != 1:
            raise ValueError('Checksum mismatch for ' + name)


def verify(directory):
    validate(directory)
    # No networking, published ports, host mounts or access to the live database.
    # The anonymous data volume is removed with the container.
    container = subprocess.check_output([
        'docker', 'run', '--pull=never', '--rm', '--detach', '--network=none',
        '-e', 'POSTGRES_DB=devops', '-e', 'POSTGRES_HOST_AUTH_METHOD=trust',
        'postgres:16-alpine', '-c', 'listen_addresses=',
    ], text=True).strip()
    try:
        cmd = ['docker', 'exec', '-i', container]
        sql = [*cmd, 'psql', '-XAtq', '-v', 'ON_ERROR_STOP=1', '-U', 'postgres', '-d', 'devops']
        for _ in range(60):
            if subprocess.run([*cmd, 'sh', '-ec', 'test "$(cat /proc/1/comm)" = postgres && '
                               'pg_isready -q -U postgres -d devops'], timeout=10).returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError('Disposable PostgreSQL did not start')
        with (directory / 'roles.sql').open('rb') as stream:
            subprocess.run(sql, stdin=stream, check=True, timeout=60)
        with (directory / 'database.dump').open('rb') as stream:
            subprocess.run([*cmd, 'pg_restore', '--exit-on-error', '--single-transaction',
                            '-U', 'postgres', '-d', 'devops'], stdin=stream, check=True, timeout=3600)
        history = subprocess.check_output(
            [*sql, '-c', 'SELECT version, filename, sha256 FROM schema_migrations ORDER BY version'],
            text=True, timeout=30).splitlines()
        scripts = sorted((ROOT / 'backend/migrations').glob('[0-9][0-9][0-9]_*.sql'))
        if not history or history != [f'{int(p.name[:3])}|{p.name}|{sha(p)}' for p in scripts]:
            raise ValueError('Migration history differs. Run with the source version of this backup.')
        # Run queries under the actual application roles. pg_restore also
        # recreates and validates foreign keys and artifact digest constraints.
        result = subprocess.check_output(sql, input="""
            BEGIN READ ONLY;
            SET LOCAL ROLE devops_api;
            SELECT 'projects', count(*) FROM project;
            SELECT 'releases', count(*) FROM release_plan;
            SELECT 'deployments', count(*) FROM deployment_record;
            SELECT 'production_claims', count(*) FROM production_claim;
            SET LOCAL ROLE devops_worker;
            SELECT 'builds', count(*) FROM build_run;
            SELECT 'repositories', count(*) FROM project_repository;
            ROLLBACK;
        """, text=True, timeout=120)
        print(f'Verified {len(history)} migrations in a disposable PostgreSQL instance')
        print(result.strip())
    finally:
        subprocess.run(['docker', 'rm', '--force', '--volumes', container],
                       stdout=subprocess.DEVNULL, timeout=60, check=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('directory', type=Path, help='Trusted directory produced by backup.py')
    verify(parser.parse_args().directory)
