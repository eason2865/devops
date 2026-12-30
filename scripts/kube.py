#!/usr/bin/env python3
"""Operate the local Kubernetes installation without changing the current context."""
import argparse
import base64
import fcntl
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import tempfile
import time
from http.client import HTTPConnection, HTTPException

ROOT = Path(__file__).resolve().parents[1]
CONFIG = ROOT / 'deploy/k8s'
STATE = ROOT / '.local/k8s'
PORT = int(os.getenv('DEVOPS_PORT', '18180'))
PROJECT = 'devops'
NODE = 'desktop-control-plane'
KUBE = ['kubectl', '--context', 'docker-desktop', '-n', PROJECT]
PARTS = ('backend', 'frontend')
WORKLOADS = {'api': 'api', 'worker': 'worker', 'frontend': 'web'}
BACKEND_ARGS = {'api': ['server'], 'worker': ['worker']}
CREDENTIALS = ('admin', 'maintainer', 'developer', 'tester', 'api', 'worker', 'db')


def output(*args, data=None, timeout=60):
    return subprocess.check_output(args, input=data, text=True, timeout=timeout).strip()


def kubectl(*args, **kw):
    return output(*KUBE, *args, **kw)


def check_local():
    nodes = json.loads(kubectl('get', 'nodes', '-o', 'json'))['items']
    if [node['metadata']['name'] for node in nodes] != [NODE]:
        raise RuntimeError('Expected a single local Docker Desktop control plane')
    ns = kubectl('get', 'namespace', PROJECT, '--ignore-not-found', '-o', 'json')
    if not ns:
        kubectl('create', 'namespace', PROJECT)
        kubectl('label', 'namespace', PROJECT, 'app.kubernetes.io/managed-by=devops')
    elif json.loads(ns)['metadata'].get('labels', {}).get('app.kubernetes.io/managed-by') != 'devops':
        raise RuntimeError('Refusing to adopt an existing namespace')


def provision(name, keys, *, database=False):
    folder = STATE / 'secrets'
    folder.mkdir(mode=0o700, exist_ok=True, parents=True)
    raw = kubectl('get', 'secret/' + name, '--ignore-not-found', '-o', 'json')
    existing = json.loads(raw)['data'] if raw else None
    if database and existing is None and kubectl('get', 'pvc/data-db-0', '--ignore-not-found', '-o', 'name'):
        raise RuntimeError('Existing database. Restore the original Kubernetes Secret before continuing.')
    args = []
    values = set()
    for key in keys:
        path = folder / key
        if existing is None and not path.exists():
            with path.open('x') as f:
                f.write(secrets.token_hex(32) + '\n')
        if not path.is_file() or path.is_symlink() or path.stat().st_mode & 0o077:
            raise RuntimeError('Expected private credential file for ' + key)
        value = path.read_text().strip()
        if not re.fullmatch('[0-9a-f]{64}', value) or value in values:
            raise RuntimeError('Invalid credential for ' + key)
        if existing is not None and base64.b64decode(existing.get(key, '')).strip() != value.encode():
            raise RuntimeError('Local credential differs from the installed Secret for ' + key)
        values.add(value)
        args.append('--from-file=' + key + '=' + str(path))
    if existing is None:
        kubectl('create', 'secret', 'generic', name, *args)


def deployment_key():
    # Only the public half is distributed. Never silently replace a lost key.
    path = STATE / 'secrets' / 'deployment.pem'
    name = 'devops-deployment-key'
    existing = kubectl('get', 'configmap/' + name, '--ignore-not-found', '-o', 'json')
    if not path.exists() and not existing:
        with path.open('xb') as output_key:
            os.fchmod(output_key.fileno(), 0o600)
            subprocess.run(['openssl', 'genrsa', '3072'], stdout=output_key, check=True)
    if not path.is_file() or path.is_symlink() or path.stat().st_mode & 0o077:
        raise RuntimeError('Restore the original, private deployment.pem key before continuing')
    public = output('openssl', 'rsa', '-in', str(path), '-pubout')
    if existing:
        if json.loads(existing)['data'].get('public.pem', '').strip() != public:
            raise RuntimeError('Deployment key does not match the installed public key')
    else:
        kubectl('create', 'configmap', name, '--from-literal=public.pem=' + public)


def credentials():
    provision('devops-credentials', CREDENTIALS, database=True)
    provision('devops-runner', ('runner',))
    deployment_key()


def import_images(refs):
    # Stream only the selected images to the local node. Pods have no Docker socket.
    save = subprocess.Popen(['docker', 'save', *refs], stdout=subprocess.PIPE)
    try:
        subprocess.run(['docker', 'exec', '-i', NODE, 'ctr', '-n', 'k8s.io', 'images',
                        'import', '--no-unpack', '-'], stdin=save.stdout, stdout=subprocess.DEVNULL,
                       check=True, timeout=240)
    finally:
        save.stdout.close()
        if save.wait(timeout=30):
            raise RuntimeError('Could not export Docker images')


def wait(resource):
    print(kubectl('rollout', 'status', resource, '--timeout=180s', timeout=190), flush=True)


def init():
    credentials()
    db = CONFIG / 'db.yaml'
    image = re.search(r'image: (postgres@sha256:[a-f0-9]{64})', db.read_text())[1]
    if subprocess.call(['docker', 'exec', NODE, 'crictl', 'inspecti', image],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL):
        if subprocess.call(['docker', 'image', 'inspect', image],
                           stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL):
            subprocess.run(['docker', 'pull', image], check=True)
        tag = 'postgres:' + image[-16:]
        subprocess.run(['docker', 'tag', image, tag], check=True)
        import_images([tag])
        output('docker', 'exec', NODE, 'ctr', '-n', 'k8s.io', 'images', 'tag', '--force',
               'docker.io/library/' + tag, 'docker.io/library/' + image)
    print(kubectl('apply', '-f', db))
    wait('statefulset/db')
    sql = sorted((ROOT / 'backend/migrations').glob('*.sql'))
    cm = kubectl('create', 'configmap', 'devops-schema', '--dry-run=client', '-o', 'yaml',
                 *['--from-file=' + str(f) for f in [CONFIG / 'init.sh', *sql]])
    kubectl('apply', '-f', '-', data=cm)
    job = kubectl('create', '-f', CONFIG / 'migrate.yaml', '-o', 'name')
    print(job, flush=True)
    print(kubectl('wait', '--for=condition=complete', job, '--timeout=130s', timeout=140))


def render(refs, job_image='devops-job:local', *, include_setup=False):
    if not re.fullmatch(r'devops-job:[a-z0-9][a-z0-9.-]{0,100}', job_image):
        raise ValueError('Invalid Job toolchain image')
    with tempfile.TemporaryDirectory() as folder:
        path = Path(folder) / 'app'
        shutil.copytree(CONFIG, path)
        worker = path / 'worker.yaml'
        worker.write_text(worker.read_text().replace('devops-job:local', job_image))
        if include_setup:
            # Kustomize requires metadata.name; installs use generateName so each
            # migration gets its own Job. Lint a disposable rendering only.
            migration = path / 'migrate.yaml'
            migration.write_text(migration.read_text().replace(
                'generateName: devops-migrate-', 'name: devops-migrate-check'))
        with (path/'kustomization.yaml').open('a') as f:
            if include_setup:
                f.write('  - db.yaml\n  - migrate.yaml\n')
            f.write('images:\n')
            for part in PARTS:
                ref = refs[part]
                if not re.fullmatch('devops-' + part + r':[a-z0-9][a-z0-9.-]{0,100}', ref):
                    raise ValueError('Invalid image reference')
                f.write(f'  - name: devops-{part}\n    newTag: "{ref.split(":")[1]}"\n')
        return output('kubectl', 'kustomize', path)


def workload_values(parts):
    # Pre-upgrade receipts store an independent image for each backend role.
    if set(parts) == set(WORKLOADS):
        return dict(parts)
    if set(parts) != set(PARTS):
        raise ValueError('Incomplete application image set')
    return {name: parts['backend' if name in BACKEND_ARGS else name] for name in WORKLOADS}


def templates():
    return {key: json.loads(kubectl('get', 'deploy/' + app, '-o', 'json'))['spec']['template']
            for key, app in WORKLOADS.items()}


def container(template, key):
    return next(c for c in template['spec']['containers'] if c['name'] == WORKLOADS[key])


def current(snapshot=None):
    live = templates() if snapshot is None else snapshot
    return {key: container(live[key], key)['image'] for key in WORKLOADS}


def wait_web():
    for _ in range(45):
        conn = HTTPConnection('127.0.0.1', PORT, timeout=2)
        try:
            conn.request('GET', '/readyz')
            if conn.getresponse().status in (200, 204):
                return
        except (OSError, HTTPException):
            pass
        finally:
            conn.close()
        time.sleep(1)
    raise RuntimeError('Gateway readiness timed out')


def matches_runtime_image(image, expected, cri):
    # CRI can report any immutable alias of the same platform config when
    # two independently built OCI indexes reference identical image layers.
    return (image.split('@')[-1] in (cri['id'], expected)
            or ('@sha256:' in image and image in (cri.get('repoDigests') or [])))


def verify(refs, ids):
    refs, ids = workload_values(refs), workload_values(ids)
    for part, app in WORKLOADS.items():
        pods = json.loads(kubectl('get', 'pods', '-l', 'app=devops-' + app, '-o', 'json'))['items']
        pods = [p for p in pods if 'deletionTimestamp' not in p['metadata']]
        expected = int(kubectl('get', 'deploy/' + app, '-o', 'jsonpath={.spec.replicas}'))
        if not pods or len(pods) != expected:
            raise RuntimeError('Unexpected replica count for ' + app)
        # Docker reports the OCI index digest. The CRI reports the platform
        # config digest. Resolve both from the same node-local image reference.
        ref = 'docker.io/library/' + refs[part]
        rows = output('docker', 'exec', NODE, 'ctr', '-n', 'k8s.io', 'images', 'ls',
                      'name==' + ref).splitlines()
        cri = json.loads(output('docker', 'exec', NODE, 'crictl', 'inspecti', ref))['status']
        if len(rows) != 2 or rows[1].split()[2] != ids[part]:
            raise RuntimeError('Imported image ID mismatch for ' + app)
        for pod in pods:
            status = next(c for c in pod['status']['containerStatuses'] if c['name'] == app)
            if (container(pod, part)['image'] != refs[part] or not status['ready']
                    or not matches_runtime_image(status['imageID'], ids[part], cri)):
                raise RuntimeError('Running image ID mismatch for ' + app)


def desired_templates(refs, snapshot):
    refs = workload_values(refs)
    target = json.loads(json.dumps(snapshot))
    for key, template in target.items():
        process = container(template, key)
        process['image'] = refs[key]
        if key in BACKEND_ARGS:
            if refs[key].startswith('devops-backend:'):
                process['args'] = BACKEND_ARGS[key]
            else:
                process.pop('args', None)
    return target


def rollout(refs, ids, snapshot, *, expected):
    # Only change Pod templates on routine promotion. Bootstrap also provisions
    # infrastructure, which is never implicitly applied by a release or rollback.
    refs = workload_values(refs)
    target = desired_templates(refs, snapshot)
    import_images(list(dict.fromkeys(refs.values())))
    for key, app in WORKLOADS.items():
        # Compare and replace in one API request. Status-only writes may
        # change resourceVersion, but must not cancel an otherwise safe patch.
        change = [{'op': 'test', 'path': '/spec/template', 'value': expected[key]},
                  {'op': 'replace', 'path': '/spec/template', 'value': target[key]}]
        print(kubectl('patch', 'deployment/' + app, '--type=json',
                      '--patch-file=/dev/stdin', data=json.dumps(change)), flush=True)
    for app in WORKLOADS.values():
        wait('deployment/' + app)
    verify(refs, ids)


def deploy(refs, ids, job_image):
    manifest = render(refs, job_image)
    import_images([*refs.values(), job_image])
    print(kubectl('apply', '-f', '-', data=manifest), flush=True)
    for app in WORKLOADS.values():
        wait('deployment/' + app)
    verify(refs, ids)


def forward():
    while True:
        subprocess.call([*KUBE, 'port-forward', '--address=127.0.0.1', 'svc/web', f'{PORT}:8080'])
        time.sleep(1)


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('action', choices=['up', 'init', 'status', 'forward', 'render', 'validate'])
    args = parser.parse_args()
    if args.action in ('render', 'validate'):
        manifest = render({k: 'devops-' + k + ':local' for k in PARTS},
                          include_setup=args.action == 'validate')
        if args.action == 'render':
            print(manifest)
        return
    if args.action == 'status':
        print(kubectl('get', 'pods,svc,pvc,jobs'))
        return
    if args.action == 'forward':
        forward()
        return
    STATE.mkdir(parents=True, exist_ok=True)
    with (STATE/'deploy.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        check_local()
        if args.action == 'init':
            init()
            return
        tag = 'bootstrap-' + secrets.token_hex(6)
        refs = {p: 'devops-' + p + ':' + tag for p in PARTS}
        job_image = os.environ.get('DEVOPS_JOB_IMAGE')
        if job_image:
            if not re.fullmatch(r'devops-job:[a-z0-9][a-z0-9.-]{0,100}', job_image):
                raise ValueError('DEVOPS_JOB_IMAGE must be a local devops-job:<tag> image')
            output('docker', 'image', 'inspect', '--format', '{{.Id}}', job_image)
        else:
            subprocess.run([ROOT/'scripts/build.sh', 'job', tag], check=True)
            job_image = 'devops-job:' + tag
        for part in PARTS:
            subprocess.run([ROOT/'scripts/build.sh', part, tag], check=True)
        ids = {part: output('docker', 'image', 'inspect', '--format', '{{.Id}}', ref)
               for part, ref in refs.items()}
        init()
        deploy(refs, ids, job_image)


if __name__ == '__main__':
    main()
