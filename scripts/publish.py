#!/usr/bin/env python3
"""Push verified stack images to an OCI registry and record immutable references."""
import argparse
import fcntl
import io
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import zipfile

import runner
from deliver import Client, validate_images


def push(source, target):
    """Compare the local tar digest with the deployed registry manifest."""
    with tempfile.TemporaryDirectory() as work:
        archive = Path(work) / 'image.tar'
        subprocess.run(['docker', 'save', '-o', archive, source], check=True, timeout=180)
        expected = runner.output('crane', 'digest', '--tarball', archive)
        if not re.fullmatch(r'sha256:[0-9a-f]{64}', expected):
            raise ValueError('Expected a SHA-256 manifest digest')
        subprocess.run(['crane', 'push', archive, target], check=True, timeout=300)
        if runner.output('crane', 'digest', target) != expected:
            raise ValueError('Registry manifest does not match the source')
        return target.rsplit(':', 1)[0] + '@' + expected


def publish(client, project, run, prefix):
    if not re.fullmatch(r'[a-z0-9.-]+(:[1-9][0-9]{0,4})?(/[a-z0-9]+([._-][a-z0-9]+)*)+', prefix):
        raise ValueError('Expected registry[:port]/namespace')
    host = prefix.split('/')[0]
    if host.startswith('-') or not ('.' in host or ':' in host or host == 'localhost'):
        raise ValueError('Specify an explicit registry host')
    base = '/projects/' + project
    grants = client.call(base)['permissions']
    if not {'deployments.report', 'artifact.download', 'release.create'} <= set(grants):
        raise ValueError('Publisher permissions required')
    selected = next((entry for entry in client.entries(base+'/runs?view=release')
                     if entry['id'] == run), None)
    if not selected:
        raise ValueError('A checked successful build is required')
    report = runner.fetch_report(project, run)
    data = client.call(base+'/artifacts/'+run+'/download')
    digest = 'sha256:' + runner.digest(data)
    if (report['project_id'], report['run_id'], report['kind'], report['artifact_digest']) != (
            project, run, 'stack', digest) or digest != selected['artifact_digest']:
        raise ValueError('Build identity or digest mismatch')
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        refs = validate_images(report, archive.read('index.html'), rollback=False)
    for part, ref in refs.items():
        image = push(ref, f'{prefix}/{part}:{report["tag"]}')
        receipt = client.call(base+'/runs/'+run+'/images',
                              {'image': image, 'artifact_digest': digest}, expect=201)
        print(receipt['image'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project', type=int)
    parser.add_argument('run', type=int)
    parser.add_argument('prefix', help='registry.example.org/team/app')
    args = parser.parse_args()
    runner.prepare()
    token = sys.stdin.readline().strip()
    if min(args.project, args.run) <= 0 or not token:
        parser.error('Supply positive IDs and a publisher PAT via standard input')
    with (runner.STATE/'runner.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        publish(Client(token), str(args.project), str(args.run), args.prefix)


if __name__ == '__main__':
    main()
