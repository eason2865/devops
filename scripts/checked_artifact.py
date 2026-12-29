"""Shared checks for optional, operator-run artifact integrations."""
from dataclasses import dataclass
from hashlib import sha256
import os
from pathlib import Path
import sys

from deliver import Client
from kube import ROOT


def credential(name, folder=None):
    folder = folder or Path(os.environ.get('DEVOPS_TOOLS_SECRETS', ROOT / '.local/tools/secrets'))
    path = folder / name
    if path.is_symlink() or not path.is_file() or path.stat().st_mode & 0o077:
        raise ValueError('Expected a private credential file: ' + name)
    value = path.read_text().strip()
    if not value or not value.isascii() or any(c.isspace() for c in value):
        raise ValueError('Invalid credential in ' + name)
    return value


@dataclass(frozen=True)
class Artifact:
    project: str
    run: str
    digest: str
    data: bytes
    template: str = ''

    @property
    def key(self):
        return f'projects/{self.project}/runs/{self.run}/{self.digest}.zip'


def publisher():
    token = sys.stdin.readline().strip()
    if not token.startswith('pat_'):
        raise ValueError('Pass the project publisher PAT on stdin')
    return Client(token)


def checked(project, run, client=None):
    if min(project, run) < 1:
        raise ValueError('Project and run IDs must be positive')
    client = client or publisher()
    base = '/projects/' + str(project)
    # This server-side filter enforces the latest quality result and requires
    # release.create. The download independently enforces artifact.download.
    entry = next((r for r in client.entries(base + '/runs?view=release') if r['id'] == str(run)), None)
    if not entry or entry['status'] != 'succeeded' or entry['check_status'] != 'passed':
        raise ValueError('Expected a retained, successful build with a passing check')
    data = client.call(base + '/artifacts/' + str(run) + '/download')
    digest = sha256(data).hexdigest()
    if 'sha256:' + digest != entry['artifact_digest']:
        raise ValueError('Build artifact digest mismatch')
    return Artifact(str(project), str(run), digest, data, entry['template_ref'])


def approved(client, project, release):
    if min(project, release) < 1:
        raise ValueError('Project and release IDs must be positive')
    path = f'/projects/{project}/releases'
    plan = next((p for p in client.entries(path) if p['id'] == str(release)), None)
    if (not plan or plan['target'] != 'staging' or plan['status'] != 'approved'
            or plan['check_status'] != 'passed' or not plan['cd_ready']
            or not plan['reviewed_by'] or plan['reviewed_by'] == plan['created_by']):
        raise ValueError('Expected an approved staging release and a current passing check')
    artifact = checked(project, int(plan['run_id']), client)
    # The release download re-evaluates the server-side gate independently.
    if ('sha256:' + artifact.digest != plan['artifact_digest']
            or client.call(f'{path}/{release}/download') != artifact.data):
        raise ValueError('The release and retained artifact do not match')
    return artifact
