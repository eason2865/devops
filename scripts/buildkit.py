#!/usr/bin/env python3
"""Export one checked stack component through a dedicated BuildKit builder."""
import argparse
import fcntl
import io
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
from zipfile import ZipFile

import runner
from checked_artifact import checked
from deliver import validate_images
from kube import PARTS, ROOT


def bundle(artifact):
    project, run = artifact.project, artifact.run
    report = runner.fetch_report(project, run)
    identity = report['project_id'], report['run_id'], report['kind'], report['artifact_digest']
    if identity != (project, run, 'stack', 'sha256:' + artifact.digest) or 'bundle_digest' not in report:
        raise ValueError('Expected a matching stack build with a bundle receipt')
    with ZipFile(io.BytesIO(artifact.data)) as archive:
        # Only validate the signed-off manifest. Do not use the default image builder.
        validate_images(report, archive.read('index.html'), rollback=True)
    with runner.operator() as request:
        data = request(f'runs/{project}/{run}/bundle.tar.gz', limit=96 * runner.MIB)
    if 'sha256:' + runner.digest(data) != report['bundle_digest']:
        raise ValueError('Build bundle digest mismatch')
    return data, report['tag']


def ensure_builder(builder, *, local_only=False):
    if not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._-]*', builder):
        raise ValueError('Invalid builder name')
    info = runner.output('docker', 'buildx', 'inspect', builder)
    if not re.search(r'^Driver:\s+docker-container\s*$', info, re.M):
        raise ValueError('A dedicated docker-container builder is required')
    if local_only:
        if not re.search(r'^Status:[ \t]+running$', info, re.M):
            raise ValueError('Start the dedicated builder before offline publication')
        nodes = re.findall(r'^Endpoint:[ \t]+(\S+)', info, re.M)
        if len(nodes) != 1 or not re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9._-]*', nodes[0]):
            raise ValueError('Expected a single local Docker context')
        endpoint = runner.output('docker', 'context', 'inspect', nodes[0],
                                 '--format', '{{.Endpoints.docker.Host}}')
        if not endpoint.startswith('unix://'):
            raise ValueError('The toolchain requires a local Docker socket')


def export(data, tag, part, output, builder, layout=None):
    if os.path.lexists(output):
        raise FileExistsError(output)
    with tempfile.TemporaryDirectory(dir=output.parent) as tmp:
        directory = Path(tmp)
        runner.unpack_bundle(data, directory)
        context = directory / 'context'
        context.mkdir()
        extra = []
        if part == 'backend':
            (directory / 'devops').rename(context / 'devops')
        else:
            (directory / 'dist').rename(context / 'dist')
            shutil.copyfile(ROOT / 'frontend/nginx.conf', context / 'nginx.conf')
            (context / 'nginx.conf').chmod(0o644)
            if layout is not None:
                # Resolve only the exact OCI index pinned by the operator recipe.
                recipe = (ROOT / part / 'Dockerfile').read_text()
                match = re.search(r'^ARG NGINX_BASE=nginx@(sha256:[a-f0-9]{64})$', recipe, re.M)
                if not match or not (layout / 'oci-layout').is_file():
                    raise ValueError('Expected a pinned nginx base and a local OCI image layout')
                source = f'gateway-base=oci-layout://{layout.resolve()}@{match[1]}'
                extra = ['--build-context', source, '--build-arg', 'NGINX_BASE=gateway-base']
        # File modification times and image metadata must survive retries.
        for path in context.rglob('*'):
            os.utime(path, (0, 0))
        image = directory / 'image.tar'
        # The reviewed operator Dockerfile is outside the job's build context.
        reference = f'devops-{part}:{tag}'
        with image.open('xb') as stream:
            subprocess.run(['docker', 'buildx', 'build', '--builder', builder, '--network=none',
                            '--build-arg', 'SOURCE_DATE_EPOCH=0', '--output=type=docker,dest=-',
                            '--tag', reference, *extra,
                            '--file', ROOT / part / 'Dockerfile', context],
                           stdout=stream, check=True, timeout=300)
        if not image.stat().st_size:
            raise ValueError('Empty image export')
        os.link(image, output)
    print(reference, output)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project', type=int)
    parser.add_argument('run', type=int)
    parser.add_argument('component', choices=PARTS)
    parser.add_argument('output', type=Path, help='New Docker image tar file')
    parser.add_argument('--builder', default='devops-buildkit')
    parser.add_argument('--nginx-layout', type=Path, help='Local pinned nginx OCI layout for offline frontend builds')
    args = parser.parse_args()
    if args.nginx_layout is not None and args.component != 'frontend':
        parser.error('--nginx-layout only applies to frontend')
    artifact = checked(args.project, args.run)
    runner.prepare()
    with (runner.STATE / 'runner.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        ensure_builder(args.builder)
        export(*bundle(artifact), args.component, args.output, args.builder, args.nginx_layout)


if __name__ == '__main__':
    main()
