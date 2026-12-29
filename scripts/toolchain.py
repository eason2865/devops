#!/usr/bin/env python3
"""Verify and archive an approved staging release, then publish local stack images."""
import argparse
from contextlib import redirect_stdout
import fcntl
import json
import os
from pathlib import Path
import sys
import tempfile

from archive import archive
import buildkit
from checked_artifact import approved, publisher
from harbor import Harbor
from jenkins import verify_once
from kube import PARTS, ROOT
import runner


def process(client, project, release, builder, layout, harbor_project):
    artifact = approved(client, project, release)
    if artifact.template not in ('local-stack@1', 'local-site@1'):
        raise ValueError('Unsupported build template')
    registry = None
    if artifact.template == 'local-stack@1':
        buildkit.ensure_builder(builder, local_only=True)
        if not (layout / 'oci-layout').is_file():
            raise ValueError('An offline nginx OCI layout is required')
        registry = Harbor(harbor_project)
    task = verify_once(artifact, use_redis=True)
    if approved(client, project, release) != artifact:
        raise ValueError('Release changed during Jenkins verification')
    location = archive(artifact)
    result = dict(project_id=artifact.project, release_id=str(release), run_id=artifact.run,
                  artifact_digest='sha256:' + artifact.digest, jenkins_build=task,
                  archive=location, images={})
    if registry is not None:
        # Build both components before the first publish. The Worker bundle is
        # fetched once, validated against the approved ZIP, then discarded.
        with (runner.STATE / 'runner.lock').open('a') as lock, tempfile.TemporaryDirectory() as tmp:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            data, tag = buildkit.bundle(artifact)
            for part in PARTS:
                buildkit.export(data, tag, part, Path(tmp) / part, builder, layout)
            for part in PARTS:
                if approved(client, project, release) != artifact:
                    raise ValueError('Release changed before publication')
                ref = registry.push(Path(tmp) / part, part, f'p{project}-r{release}-{tag}')
                result['images'][part] = ref
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project', type=int)
    parser.add_argument('release', type=int, help='Approved staging release ID, not a run ID')
    parser.add_argument('--builder', default='devops-buildkit')
    parser.add_argument('--nginx-layout', type=Path, default=ROOT / '.local/harbor/nginx-layout')
    parser.add_argument('--harbor-project', default='devops')
    args = parser.parse_args()
    os.umask(0o077)
    runner.prepare()
    # A successful command emits one machine-readable receipt on stdout.
    with redirect_stdout(sys.stderr):
        result = process(publisher(), args.project, args.release, args.builder,
                         args.nginx_layout, args.harbor_project)
    print(json.dumps(result, sort_keys=True))


if __name__ == '__main__':
    main()
