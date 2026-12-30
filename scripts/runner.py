#!/usr/bin/env python3
"""Bind trusted Git snapshots and retrieve artifacts from the Kubernetes Worker."""
import argparse
from contextlib import contextmanager
import hashlib
from http.client import HTTPConnection
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import selectors
import shutil
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
from urllib.parse import urlencode

import kube as stack
from cluster import configured

ROOT = stack.ROOT
CLUSTER = configured()
STATE = (CLUSTER.directory if CLUSTER else ROOT / '.local') / 'delivery'
SOURCES = STATE / 'sources'
RUNS = STATE / 'runs'
MIB = 1 << 20


def digest(data):
    return hashlib.sha256(data).hexdigest()


def save(path, obj):
    with tempfile.NamedTemporaryFile('w', dir=path.parent, delete=False) as out:
        json.dump(obj, out, indent=2)
    os.replace(out.name, path)


def output(*args, cwd=ROOT):
    return subprocess.check_output(args, cwd=cwd, text=True, timeout=90).strip()


@contextmanager
def operator():
    # A short-lived, loopback-only tunnel to the internal Worker. No host daemon
    # or exec permissions are needed by the build job.
    directory = CLUSTER.directory if CLUSTER else stack.STATE
    kube = CLUSTER.kube if CLUSTER else stack.KUBE
    token = (directory/'secrets/runner').read_text().strip()
    proc = subprocess.Popen([*kube, 'port-forward', '--address=127.0.0.1',
                             'service/worker', ':8081'], stdout=subprocess.PIPE)
    try:
        with selectors.DefaultSelector() as poll:
            poll.register(proc.stdout, selectors.EVENT_READ)
            if not poll.select(timeout=20):
                raise TimeoutError('Worker port forward did not start')
            m = re.match(rb'Forwarding from 127\.0\.0\.1:(\d+) -> 8081', proc.stdout.readline())
            if not m:
                raise RuntimeError('Could not connect to Kubernetes Worker')
            port = int(m[1])

        def request(path, body=None, limit=3*MIB):
            conn = HTTPConnection('127.0.0.1', port, timeout=45)
            try:
                conn.request('GET' if body is None else 'POST', '/operator/'+path,
                             body, {'Authorization': 'Bearer '+token})
                with conn.getresponse() as res:
                    if res.status != 200:
                        raise RuntimeError(f'Worker returned HTTP {res.status} for {path.split("?")[0]}')
                    data = res.read(limit+1)
                    if len(data) > limit:
                        raise ValueError('Oversized Worker response')
                    return data
            finally:
                conn.close()
        yield request
    finally:
        proc.terminate()
        proc.stdout.close()
        proc.wait(timeout=10)


def upload(source, data, *, inherited_by=None):
    if len(data) > 32*MIB or digest(data) != source['sha']:
        raise ValueError('Invalid source archive, maximum size is 32 MiB')
    with operator() as request:
        params = dict(source)
        if inherited_by:
            params['inherited_by'] = inherited_by
        if 'extra_sources' in params:
            params['extra_sources'] = json.dumps(params['extra_sources'], separators=(',', ':'))
        request('bind?'+urlencode(params), data)
    save(SOURCES/(source['project_id']+'.json'), source)
    print('Bound', json.dumps(source), flush=True)
    return source


def revision(path):
    return output('git', 'rev-parse', '--verify', 'HEAD^{commit}', cwd=path)


def git_archive(path, commit):
    if not re.fullmatch('[a-f0-9]{40}', commit):
        raise ValueError('Invalid Git object ID')
    # Enforce the upload limit while reading, before writing any local archive.
    with subprocess.Popen(['git', 'archive', '--format=tar', commit], cwd=path,
                          stdout=subprocess.PIPE) as proc:
        deadline = threading.Timer(60, proc.kill)
        deadline.start()
        try:
            data = proc.stdout.read(32*MIB+1)
            if len(data) > 32*MIB:
                raise ValueError('Source archive exceeds 32 MiB')
            if proc.wait() != 0:
                raise RuntimeError('Git archive failed or timed out')
        finally:
            deadline.cancel()
            if proc.poll() is None:
                proc.kill()
    return data


def repositories(values):
    if len(values) > 8:
        raise ValueError('At most eight extra sources are supported')
    repos = {}
    for value in values:
        alias, _, raw = value.partition('=')
        if not re.fullmatch('[a-z][a-z0-9_-]{0,31}', alias) or alias in repos or not raw:
            raise ValueError('Use unique --extra-source alias=/path/to/git-checkout')
        repo = Path(raw).resolve(strict=True)
        if output('git', 'rev-parse', '--show-prefix', cwd=repo):
            raise ValueError('Use the root of a trusted Git checkout')
        repos[alias] = repo
    return dict(sorted(repos.items()))


def compose(commit, extras, archives):
    # Pin every commit inside the hashed tar even for commits with identical trees.
    headers = {'comment': commit, 'devops.sources': json.dumps(extras, separators=(',', ':'))}
    merged = io.BytesIO()
    with tarfile.open(fileobj=merged, mode='w:', pax_headers=headers) as target:
        for prefix, data in archives:
            with tarfile.open(fileobj=io.BytesIO(data), mode='r:') as source:
                for item in source:
                    path = PurePosixPath(item.name)
                    if (not path.parts or path.is_absolute() or '..' in path.parts or
                            not (item.isfile() or item.isdir())):
                        raise ValueError('Only ordinary Git files and directories are supported')
                    if prefix == '' and path.parts[0] == '.sources':
                        raise ValueError('The main repository uses the reserved .sources path')
                    # Webhooks keep the previous immutable extras and replace only the primary.
                    if prefix is None and path.parts[0] != '.sources':
                        continue
                    dest = tarfile.TarInfo((prefix or '') + str(path))
                    dest.type, dest.size, dest.mtime = item.type, item.size, item.mtime
                    dest.mode = 0o755 if item.isdir() or item.mode & 0o111 else 0o644
                    target.addfile(dest, source.extractfile(item) if item.isfile() else None)
                    if merged.tell() > 32*MIB:
                        raise ValueError('Combined source exceeds 32 MiB')
    data = merged.getvalue()
    if len(data) > 32*MIB:
        raise ValueError('Combined source exceeds 32 MiB')
    return data


def saved_archive(binding):
    if not re.fullmatch('[a-f0-9]{64}', binding['sha']):
        raise ValueError('Invalid saved binding')
    path = SOURCES/(binding['sha']+'.tar')
    if path.stat().st_size > 32*MIB:
        raise ValueError('Oversized saved source')
    data = path.read_bytes()
    if digest(data) != binding['sha']:
        raise ValueError('Saved source digest mismatch')
    return data


def pin(project, kind, repository=None, *, commit=None, extra_sources=(), reuse=None, inherited_by=None):
    if kind in ('site', 'archive') and not repository:
        raise ValueError('Provide the local Git repository with --repository')
    path = Path(repository).resolve() if repository else ROOT
    if commit is None:
        commit = revision(path)
    repos = repositories(extra_sources)
    extras = [dict(alias=alias, commit=revision(repo)) for alias, repo in repos.items()]
    if reuse and reuse.get('extra_sources'):
        if repos or reuse['project_id'] != project or reuse['kind'] != kind:
            raise ValueError('Mismatched saved binding')
        extras = reuse['extra_sources']

    def archives():
        yield '', git_archive(path, commit)
        if reuse and reuse.get('extra_sources'):
            data = saved_archive(reuse)
            with tarfile.open(fileobj=io.BytesIO(data), mode='r:') as saved:
                if json.loads(saved.pax_headers['devops.sources']) != extras:
                    raise ValueError('Saved source manifest mismatch')
            yield None, data
        else:
            for item in extras:
                yield '.sources/'+item['alias']+'/', git_archive(repos[item['alias']], item['commit'])

    data = compose(commit, extras, archives()) if extras else git_archive(path, commit)
    source = dict(project_id=project, kind=kind, commit=commit, sha=digest(data))
    if extras:
        source['extra_sources'] = extras
    with tempfile.NamedTemporaryFile(dir=SOURCES, delete=False) as out:
        out.write(data)
    os.replace(out.name, SOURCES/(source['sha']+'.tar'))
    return upload(source, data, inherited_by=inherited_by)


def sync(project):
    """Re-upload the archived source for one existing binding after migration."""
    source = json.loads((SOURCES/(project+'.json')).read_text())
    if source['project_id'] != project:
        raise ValueError('Invalid saved binding')
    return upload(source, saved_archive(source))


def image_id(ref):
    return output('docker', 'image', 'inspect', '--format', '{{.Id}}', ref)


def fetch_report(project, run_id):
    folder = RUNS/f'{project}-{run_id}'
    folder.mkdir(parents=True, exist_ok=True)
    if not (folder/'build.json').exists():
        with operator() as request:
            base = f'runs/{project}/{run_id}/'
            report = json.loads(request(base+'build.json'))
            artifact = request(base+'artifact.zip')
            if (report['project_id'] != project or report['run_id'] != run_id
                    or report['artifact_digest'] != 'sha256:'+digest(artifact)):
                raise ValueError('Inconsistent Worker response')
            (folder/'artifact.zip').write_bytes(artifact)
            save(folder/'build.json', report)
    return json.loads((folder/'build.json').read_text())


def run_job(project, run_id):
    """Wait for an already queued build. The Worker owns dispatch and retries."""
    deadline = time.monotonic() + 2450
    while time.monotonic() < deadline:
        with operator() as request:
            state = request(f'runs/{project}/{run_id}/state').decode()
        if state == 'succeeded':
            return fetch_report(project, run_id)
        if state not in ('pending', 'running'):
            raise RuntimeError(f'Build {run_id} ended with status {state}')
        time.sleep(3)
    raise TimeoutError('Build did not reach a terminal state')


def unpack_bundle(data, directory):
    # Never run project-supplied build commands on the operator's machine. The
    # only accepted members are a single binary and regular frontend assets.
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as archive:
        remaining = 128*MIB
        for index, member in enumerate(archive):
            name = PurePosixPath(member.name)
            remaining -= member.size
            if (index >= 4096 or remaining < 0 or not member.isfile() or '..' in name.parts
                    or (member.name != 'devops' and not member.name.startswith('dist/'))):
                raise ValueError('Invalid build output')
            target = directory/name
            target.parent.mkdir(mode=0o755, exist_ok=True, parents=True)
            with target.open('xb') as out:
                shutil.copyfileobj(archive.extractfile(member), out)
            target.chmod(0o644)
    for item in (directory/'devops', directory/'dist/index.html'):
        if not item.is_file():
            raise ValueError('Incomplete build outputs')
    for path in (directory/'dist', *(directory/'dist').rglob('*')):
        if path.is_dir():
            path.chmod(0o755)


def materialize(report):
    """Package the approved binary and dist assets using local operator recipes."""
    project, run = report['project_id'], report['run_id']
    tag = report['tag']
    if (not re.fullmatch('[1-9][0-9]*', project) or not re.fullmatch('[1-9][0-9]*', run)
            or not re.fullmatch('ci-[0-9a-f]{12}-'+run+'-[0-9a-f]{6}', tag)):
        raise ValueError('Invalid build identifiers')
    folder = RUNS/f'{project}-{run}'
    record = folder/'images.json'
    previous = json.loads(record.read_text()) if record.exists() else {
        'digest': report['bundle_digest'], 'images': {}}
    if previous['digest'] != report['bundle_digest']:
        raise ValueError('Image receipt conflicts with approved digest')
    images = previous['images']
    for part, item in images.items():
        if item['ref'] != f'devops-{part}:{tag}' or image_id(item['ref']) != item['id']:
            raise ValueError('Local image has changed')
    if set(images) == set(stack.PARTS):
        return images
    with operator() as request:
        data = request(f'runs/{project}/{run}/bundle.tar.gz', limit=96*MIB)
    if 'sha256:'+digest(data) != report['bundle_digest']:
        raise ValueError('Approved build output digest mismatch')
    with tempfile.TemporaryDirectory() as tmp:
        directory = Path(tmp)
        unpack_bundle(data, directory)
        shutil.copyfile(ROOT/'frontend/nginx.conf', directory/'nginx.conf')
        (directory/'nginx.conf').chmod(0o644)
        for part in stack.PARTS:
            if part in images:
                continue
            ref = f'devops-{part}:{tag}'
            if not subprocess.call(['docker', 'image', 'inspect', ref],
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL):
                raise ValueError('Refusing to overwrite existing image '+ref)
            args = []
            if part == 'frontend':
                base = re.search(r'^ARG NGINX_BASE=(.+)$', (ROOT/'frontend/Dockerfile').read_text(), re.M)[1]
                local = 'devops-nginx:'+base.split(':')[-1]
                subprocess.run(['docker', 'tag', base, local], check=True)
                args = ['--build-arg', 'NGINX_BASE='+local]
            subprocess.run(['docker', 'build', '--pull=false', *args,
                            '-f', ROOT/part/'Dockerfile', '-t', ref, directory], check=True, timeout=300)
            images[part] = {'ref': ref, 'id': image_id(ref)}
            save(record, previous)
    return images


def prepare():
    os.chdir(ROOT)
    os.umask(0o077)
    for folder in (SOURCES, RUNS):
        folder.mkdir(parents=True, exist_ok=True)


def main():
    prepare()
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest='action', required=True)
    bind = actions.add_parser('bind')
    bind.add_argument('project', type=int)
    bind.add_argument('kind', choices=['stack', 'site', 'archive'])
    bind.add_argument('--repository', type=Path)
    bind.add_argument('--extra-source', metavar='ALIAS=PATH', action='append', default=[],
                      help='Also pin a trusted Git checkout at .sources/ALIAS/ (repeat up to eight times)')
    actions.add_parser('sync').add_argument('project', type=int)
    for name in ('wait', 'logs'):
        job = actions.add_parser(name)
        job.add_argument('project', type=int)
        job.add_argument('run_id', type=int)
    args = parser.parse_args()
    project = str(args.project)
    if args.action == 'bind':
        pin(project, args.kind, args.repository, extra_sources=args.extra_source)
    elif args.action == 'sync':
        sync(project)
    elif args.action == 'wait':
        print(json.dumps(run_job(project, str(args.run_id)), indent=2))
    else:
        with operator() as request:
            log = request(f'runs/{project}/{args.run_id}/build.log')
            sys.stdout.buffer.write(log)


if __name__ == '__main__':
    main()
