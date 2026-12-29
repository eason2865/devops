"""Push one local BuildKit OCI manifest to a private Harbor over loopback TLS."""
from base64 import b64encode
from hashlib import sha256
from http.client import HTTPSConnection
import json
import os
from pathlib import Path
import re
import ssl
import tarfile
from urllib.parse import urlencode, urlsplit

from checked_artifact import credential
from kube import PARTS, ROOT

MANIFEST = 'application/vnd.oci.image.manifest.v1+json'


def blob(archive, descriptor):
    digest = descriptor['digest']
    if not re.fullmatch('sha256:[0-9a-f]{64}', digest):
        raise ValueError('Expected a SHA-256 OCI descriptor')
    member = archive.getmember('blobs/sha256/' + digest[7:])
    if not member.isfile() or member.size != descriptor['size'] or member.size > 256 << 20:
        raise ValueError('Invalid or oversized OCI member')
    data = archive.extractfile(member).read()
    if 'sha256:' + sha256(data).hexdigest() != digest:
        raise ValueError('OCI blob digest mismatch')
    return data


class Harbor:
    def __init__(self, project):
        if not re.fullmatch('[a-z0-9]+(?:[._-][a-z0-9]+)*', project):
            raise ValueError('Expected a Harbor project name')
        folder = Path(os.environ.get('DEVOPS_HARBOR_SECRETS', ROOT / '.local/harbor/secrets'))
        self.port = int(os.environ.get('DEVOPS_HARBOR_PORT', '18443'))
        self.project = project
        self.context = ssl.create_default_context(cafile=folder / 'ca.crt')
        pair = credential('robot-name', folder) + ':' + credential('robot-token', folder)
        self.basic = 'Basic ' + b64encode(pair.encode()).decode()

    def request(self, auth, path, method='GET', body=None, allowed=(200,), content='application/octet-stream'):
        # Never follow redirects or send credentials to a registry-provided host.
        conn = HTTPSConnection('127.0.0.1', self.port, context=self.context, timeout=90)
        try:
            headers = {'Authorization': auth, 'Content-Type': content, 'Accept': MANIFEST + ', application/json'}
            conn.request(method, path, body, headers)
            with conn.getresponse() as response:
                if response.status not in allowed:
                    raise RuntimeError(f'Harbor {method} {path.split("?")[0]} HTTP {response.status}')
                return response.status, response.headers, response.read(2 << 20)
        finally:
            conn.close()

    def push(self, image, part, tag):
        if part not in PARTS or not re.fullmatch('[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}', tag):
            raise ValueError('Invalid component or tag')
        repo = f'{self.project}/{part}'
        base = '/v2/' + repo + '/'
        query = urlencode({'service': 'harbor-registry', 'scope': 'repository:' + repo + ':pull,push'})
        auth = 'Bearer ' + json.loads(self.request(self.basic, '/service/token?' + query)[2])['token']
        with tarfile.open(image, 'r:') as archive:
            index = json.loads(archive.extractfile('index.json').read(1 << 20))
            entry, = index['manifests']
            raw = blob(archive, entry)
            manifest = json.loads(raw)
            if manifest['schemaVersion'] != 2 or manifest['mediaType'] != MANIFEST:
                raise ValueError('Expected a single OCI image manifest')
            ref = base + 'manifests/' + tag
            status, headers, _ = self.request(auth, ref, 'HEAD', allowed=(200, 404))
            if status == 200 and headers.get('Docker-Content-Digest') != entry['digest']:
                raise ValueError('Refusing to replace an existing Harbor tag')
            if status == 404:
                for item in [manifest['config'], *manifest['layers']]:
                    data = blob(archive, item)
                    _, headers, _ = self.request(auth, base + 'blobs/uploads/', 'POST', b'', (202,))
                    location = urlsplit(headers['Location'])
                    if not location.path.startswith(base + 'blobs/uploads/'):
                        raise ValueError('Unexpected Harbor upload location')
                    query = urlencode({'digest': item['digest']})
                    path = location.path + '?' + (location.query + '&' if location.query else '') + query
                    self.request(auth, path, 'PUT', data, (201,))
                self.request(auth, ref, 'PUT', raw, (201,), MANIFEST)
            _, headers, actual = self.request(auth, ref)
            if headers.get('Docker-Content-Digest') != entry['digest'] or actual != raw:
                raise ValueError('Harbor manifest mismatch')
            return f"127.0.0.1:{self.port}/{repo}@{entry['digest']}"
