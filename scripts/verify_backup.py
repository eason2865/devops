"""Verify a trusted backup using offline PostgreSQL and optionally stage its delivery files."""
import argparse
import hashlib
import html
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import tempfile
import time
import zipfile

import kube


def sha(path):
    digest = hashlib.sha256()
    with path.open('rb') as stream:
        while block := stream.read(1 << 20):
            digest.update(block)
    return digest.hexdigest()


def check_files(directory, manifest, names):
    path = directory / manifest
    if path.is_symlink() or not path.is_file():
        raise ValueError('Missing checksum list ' + manifest)
    lines = path.read_text().splitlines()
    for name in names:
        file = directory / name
        if file.is_symlink() or not file.is_file() or lines.count(sha(file) + '  ' + name) != 1:
            raise ValueError('Missing backup or checksum mismatch for ' + name)
    if len(lines) != len(names):
        raise ValueError('Unexpected entries in ' + manifest)


def validate(directory):
    database = ['roles.sql', 'database.dump']
    delivery = ['delivery.tar', 'operator.tar']
    # Earlier operators kept the volume checksums separately. Never silently
    # downgrade a partial set to a successful database-only verification.
    if os.path.lexists(directory / 'VOLUME.sha256'):
        check_files(directory, 'SHA256SUMS', database)
        if os.path.lexists(directory / 'claims.tar'):
            raise ValueError('Mixed backup formats')
        check_files(directory, 'VOLUME.sha256', delivery)
        return delivery
    delivery.append('claims.tar')
    if not any(os.path.lexists(directory / f) for f in delivery):
        delivery = []
    check_files(directory, 'SHA256SUMS', database + delivery)
    return delivery


def unpack(archive, dest):
    # No extractall, links, devices, overwrites or inherited permissions.
    dest.mkdir(mode=0o700)
    with tarfile.open(archive, 'r:') as tar:
        for entry in tar:
            path = Path(entry.name)
            if path.is_absolute() or '..' in path.parts or entry.issparse():
                raise ValueError('Invalid archived path')
            output = dest / path
            if entry.isdir():
                output.mkdir(mode=0o700, parents=True, exist_ok=True)
            elif entry.isreg():
                output.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
                with tar.extractfile(entry) as src, output.open('xb') as dst:
                    shutil.copyfileobj(src, dst, 1024 * 1024)
            else:
                raise ValueError('Unsupported delivery archive entry')


def check_run(root, row):
    project, run, kind, commit, source, artifact, retention = row
    key = f'{project}-{run}'
    work = root / 'delivery/runs' / key
    operator = root / 'operator/runs' / key
    # Before Kubernetes Jobs, the only copy lived on the operator.
    folder = work if (work / 'build.json').exists() else operator
    report = json.loads((folder / 'build.json').read_text())
    if (report['project_id'], report['run_id'], report['kind'], report['commit'],
            report['sha'], report['artifact_digest']) != tuple(row[:6]):
        raise ValueError('Build receipt differs from database for ' + key)
    if folder == operator and 'images' not in report:
        raise ValueError('Worker output missing for ' + key)
    for location in {folder, operator}:
        if location == folder or (location / 'build.json').exists():
            if ('sha256:' + sha(location / 'artifact.zip') != artifact
                    or json.loads((location / 'build.json').read_text()) != report):
                raise ValueError('Inconsistent operator or volume artifact for ' + key)
    if kind != 'stack':
        return False
    # The approved ZIP, whose digest is pinned by PostgreSQL, authenticates
    # the bundle digest. A locally edited build.json alone is insufficient.
    with zipfile.ZipFile(folder / 'artifact.zip') as archive:
        with archive.open('index.html') as page:
            body = page.read(1048577)
    manifest = re.search(rb'<pre>(.*?)</pre>', body, re.S)
    if (len(body) > 1048576 or not manifest or json.loads(html.unescape(manifest[1].decode()))
            != {k: v for k, v in report.items() if k != 'artifact_digest'}):
        raise ValueError('Build manifest mismatch for ' + key)
    if 'bundle_digest' in report and retention == 'retained':
        if 'sha256:' + sha(work / 'bundle.tar.gz') != report['bundle_digest']:
            raise ValueError('Deployment bundle mismatch for ' + key)
        return True
    return False


def check_rollback(root, row):
    project, run, target, release, env, kind, address, namespace = row
    folder = root / 'operator/runs' / f'{project}-{run}'
    path = folder / f'prior-{release}.json'
    if not path.exists():
        path = folder / 'prior.json'
    previous = json.loads(path.read_text())
    if not isinstance(previous, dict) or not previous:
        raise ValueError('Invalid rollback record for release ' + release)
    if target == 'devops':
        refs, ids = previous['refs'], previous['ids']
        if (not isinstance(refs, dict) or set(refs) != set(ids)
                or not all(isinstance(ref, str) and ref for ref in refs.values())
                or not all(re.fullmatch(r'sha256:[a-f0-9]{64}', ids[name]) for name in refs)):
            raise ValueError('Invalid rollback images for release ' + release)
        expected = kube.workload_values(refs)
        # Legacy records may predate Pod template capture.
        if 'templates' not in previous and path.name != 'prior.json':
            raise ValueError('Missing rollback templates for release ' + release)
        if 'templates' in previous and kube.current(previous['templates']) != expected:
            raise ValueError('Rollback templates differ from recorded images for release ' + release)
        if env and (kind, address, namespace) != ('kubernetes', 'docker-desktop', 'devops'):
            raise ValueError('Local deployment target changed for release ' + release)
        return
    # Site adapters own the shape of their previous state. Their binding,
    # however, must match the approved project and environment on recovery.
    binding = json.loads((folder / f'site-{release}.json').read_text())
    coordinates = (binding['kind'], binding['address'], binding['namespace'])
    if (binding['project'] != project or binding['environment_id'] != env
            or not binding['address'] or binding['kind'] not in ('vm', 'kubernetes')
            or (binding['kind'] == 'kubernetes') != bool(binding['namespace'])
            or (env and coordinates != (kind, address, namespace))):
        raise ValueError('Site adapter target changed for release ' + release)



def check_helm_journal(root, identity, operation, image, chart, version, receipt):
    project, release, actor, fingerprint = identity
    path = root / 'claims' / f'helm-{project}-{release}.json'
    invalid = ValueError('Invalid Helm recovery journal for release ' + release)
    try:
        state = json.loads(path.read_text())
        bound, phase = state['binding'], state['phase']
        digest = hashlib.sha256(json.dumps(bound, sort_keys=True).encode()).hexdigest()
        if (state['key'] != operation or state['rollout_strategy'] != 'helm'
                or (state['project'], state['release'], state['actor']) != (project, release, actor)
                or digest != fingerprint or not image or state['image'] != image
                or not chart or bound['chart'] != chart or not version or bound['next_version'] != version
                or not bound['version'] or type(bound['revision']) is not int or bound['revision'] < 1
                or not bound['deployment_uid'] or not bound['service_uid'] or not bound['image']
                or any(not re.fullmatch('[0-9a-f]{64}', bound[k])
                       for k in ('manifest', 'rendered', 'scope', 'stable', 'service'))):
            raise invalid
        # A failed Helm command may start restoration before there is a
        # healthy live snapshot. All post-upgrade phases must retain one.
        if phase in ('observing', 'report', 'done') or 'active' in state:
            active = state['active']
            if (active['image'] != image or any(active[k] != bound[k] for k in ('deployment_uid', 'service_uid'))
                    or any(not re.fullmatch('[0-9a-f]{64}', active[k]) for k in ('stable', 'service'))):
                raise invalid
        # A lost HTTP response leaves the journal one step behind the database.
        # An acknowledged deployment, however, must have its original receipt.
        allowed = {'prepared': ('',), 'observing': ('',), 'report': ('', 'succeeded'), 'done': ('succeeded',)}
        if phase == 'restoring':
            if (type(state['manual']) is not bool or type(state.get('unconfirmed', False)) is not bool
                    or not isinstance(state['failure'], str)
                    or (not state['failure'] and (not state['manual'] or 'active' not in state))):
                raise invalid
            if state['failure']:
                allowed[phase] = ('', 'failed')
            else:
                allowed[phase] = ('', 'succeeded') if state.get('unconfirmed') else ('succeeded',)
        if receipt not in allowed[phase]:
            raise invalid
    except (OSError, json.JSONDecodeError, KeyError, TypeError):
        raise invalid from None


def check_delivery(root, sql):
    def rows(query):
        data = subprocess.check_output([*sql, '-c', query], text=True, timeout=120)
        return [line.split('|') for line in data.splitlines()]

    sources = rows('SELECT archive_sha FROM local_source UNION SELECT archive_sha FROM pipeline_source')
    for digest, in sources:
        if (not re.fullmatch('[0-9a-f]{64}', digest)
                or sha(root / 'delivery/sources' / (digest + '.tar')) != digest):
            raise ValueError('Invalid active source archive')
    runs = rows("""SELECT project_id,id,split_part(substr(template_ref,7),'@',1),
                    substr(source_ref,5),sha,artifact_digest,bundle_status
                    FROM build_run WHERE status='succeeded' ORDER BY id""")
    bundles = sum(check_run(root, row) for row in runs)
    # A failed deployment does not replace the last working version. Older
    # unscoped records predate environment bindings and may have been superseded.
    staging = rows("""WITH history AS (
            SELECT d.project_id,d.run_id,d.target,d.release_id,d.id,d.action,r.environment_id,
                max(d.id) OVER (PARTITION BY d.project_id,d.target) AS latest,
                row_number() OVER (PARTITION BY d.project_id,d.target,r.environment_id
                                   ORDER BY d.id DESC) AS position
            FROM deployment_record d JOIN release_plan r
                ON (r.project_id,r.id)=(d.project_id,d.release_id)
            WHERE d.status='succeeded' AND r.target='staging' AND d.target IN ('devops','site')
        )
        SELECT h.project_id,h.run_id,h.target,h.release_id,h.environment_id,res.kind,res.address,e.namespace
        FROM history h LEFT JOIN project_environment e
            ON (e.project_id,e.id)=(h.project_id,h.environment_id)
        LEFT JOIN project_resource res ON (res.project_id,res.id)=(e.project_id,e.resource_id)
        WHERE h.position=1 AND h.action='deploy' AND (h.environment_id IS NOT NULL OR h.id=h.latest)""")
    for row in staging:
        check_rollback(root, row)
    claims = rows("""SELECT c.project_id,c.release_id,c.created_by,c.target_fingerprint,c.operation_id,
                            coalesce(to_jsonb(c)->>'rollout_strategy','canary'),to_jsonb(p)->>'image',
                            to_jsonb(p)->'helm'->>'chart',to_jsonb(p)->'helm'->>'version',
                            CASE WHEN r.id IS NULL THEN ''
                                 WHEN r.created_by=c.created_by AND r.operation_key=c.operation_id||'-deploy-'||r.status
                                 THEN r.status ELSE 'mismatch' END
                     FROM production_claim c JOIN release_plan p ON (p.project_id,p.id)=(c.project_id,c.release_id)
                     LEFT JOIN deployment_record r ON (r.project_id,r.release_id)=(c.project_id,c.release_id)
                        AND r.target='production' AND r.action='deploy'
                     WHERE NOT EXISTS (
                         SELECT FROM deployment_record d WHERE d.project_id=c.project_id
                         AND d.release_id=c.release_id AND d.action='rollback' AND d.status='succeeded')""")
    for *identity, operation, strategy, image, chart, version, receipt in claims:
        name = hashlib.sha256(json.dumps(identity).encode()).hexdigest()
        journal = root / 'claims' / name
        if not journal.is_file() or journal.read_text() != operation:
            raise ValueError('Missing original production operation for release ' + identity[1])
        if strategy == 'helm':
            check_helm_journal(root, identity, operation, image, chart, version, receipt)
    print(f'Checked {len(sources)} active source archives, {len(runs)} artifacts, '
          f'{bundles} retained bundles, {len(staging)} staging rollback records and {len(claims)} production operations')


def verify(directory, *, require_delivery=False, stage_to=None):
    files = validate(directory)
    if not files and (require_delivery or stage_to is not None):
        raise ValueError('A delivery backup is required')
    if stage_to is not None and os.path.lexists(stage_to):
        raise FileExistsError('Choose a new, unused staging directory')
    with tempfile.TemporaryDirectory(dir=stage_to.parent if stage_to else None) as tmp:
        root = Path(tmp) / 'staging'
        root.mkdir(mode=0o700)
        for name in files:
            unpack(directory / name, root / Path(name).stem)
        restore_database(directory, root if files else None)
        if stage_to:
            if os.path.lexists(stage_to):
                raise FileExistsError('Staging directory already exists')
            root.rename(stage_to)
            print('Verified delivery data staged in', stage_to)


def restore_database(directory, delivery):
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
        scripts = sorted((kube.ROOT / 'backend/migrations').glob('[0-9][0-9][0-9]_*.sql'))
        if not history or history != [f'{int(p.name[:3])}|{p.name}|{sha(p)}' for p in scripts]:
            raise ValueError('Migration history differs. Run with the source version of this backup.')
        # Run queries under the actual application roles. pg_restore also
        # recreates and validates foreign keys and artifact digest constraints.
        result = subprocess.check_output(sql, input="""
            BEGIN READ ONLY;
            SET LOCAL ROLE devops_api;
            SELECT 'projects', count(*) FROM project;
            SELECT 'restricted_ci', count(*) FROM ci_run_policy WHERE cardinality(member_ids)>0;
            SELECT 'restricted_edit_ci', count(*) FROM ci_edit_policy WHERE cardinality(member_ids)>0;
            SELECT 'restricted_edit_cd', count(*) FROM cd_edit_policy WHERE cardinality(member_ids)>0;
            SELECT 'restricted_request_cd', count(*) FROM cd_request_policy WHERE cardinality(member_ids)>0;
            SELECT 'releases', count(*) FROM release_plan;
            SELECT 'release_plans', count(*) FROM release_batch;
            SELECT 'deployments', count(*) FROM deployment_record;
            SELECT 'production_claims', count(*) FROM production_claim;
            SELECT 'staging_admissions', count(*) FROM staging_admission;
            SELECT 'test_reports', count(*) FROM build_test_report;
            SELECT 'coverage_reports', count(*) FROM build_coverage_report;
            SELECT 'resource_probes', count(*) FROM resource_probe;
            SET LOCAL ROLE devops_worker;
            SELECT 'builds', count(*) FROM build_run;
            SELECT 'repositories', count(*) FROM project_repository;
            ROLLBACK;
        """, text=True, timeout=120)
        if delivery:
            check_delivery(delivery, sql)
        else:
            print('Database-only backup. Delivery files not checked.')
        print(f'Verified {len(history)} migrations in a disposable PostgreSQL instance')
        print(result.strip())
    finally:
        subprocess.run(['docker', 'rm', '--force', '--volumes', container],
                       stdout=subprocess.DEVNULL, timeout=60, check=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('directory', type=Path, help='Trusted directory produced by backup.py')
    parser.add_argument('--require-delivery', action='store_true', help='Reject database-only backups')
    parser.add_argument('--stage-to', type=Path, help='Stage verified delivery files in a new directory')
    os.umask(0o077)
    verify(**vars(parser.parse_args()))
