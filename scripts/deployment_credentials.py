"""Resolve only operator-pinned Kubernetes credentials for an approved release."""
import base64
from contextlib import contextmanager
import hashlib
import json
from pathlib import Path
import re
import tempfile

from kube import STATE
from cluster import configured


def decode(value):
    if not isinstance(value, str) or not value:
        raise ValueError('Invalid embedded credential')
    return base64.b64decode(''.join(value.split()), validate=True)


def unseal(token, config, keyfile):
    from jwcrypto import jwk, jwe

    if keyfile.is_symlink() or not keyfile.is_file() or keyfile.stat().st_mode & 0o077:
        raise ValueError('Private deployment key must be readable by owner only')
    if not isinstance(token, str) or len(token) > 60000 or token.count('.') != 4:
        raise ValueError('Invalid credential envelope')
    key = jwk.JWK.from_pem(keyfile.read_bytes())
    message = jwe.JWE(algs=['RSA-OAEP-256', 'A256GCM'])
    message.deserialize(token, key)
    header = message.jose_header
    if (set(header) != {'alg', 'enc', 'kid', 'server', 'context', 'ca', 'project'} or
            header['project'] != config['project'] or header['context'] != config['context'] or
            header['server'] != config['api_server'] or header['ca'] != config['ca_sha256']):
        raise ValueError('Deployment identity mismatch')
    payload = json.loads(message.payload)
    ca, auth = payload['certificate'], payload['auth']
    if hashlib.sha256(decode(ca)).hexdigest() != config['ca_sha256'] or not isinstance(auth, dict):
        raise ValueError('Invalid CA or credentials')
    # Build a new, minimal config. Never accept exec, local paths, proxy,
    # auth plugins or TLS overrides, even from a crafted encrypted payload.
    if set(auth) == {'client-certificate-data', 'client-key-data'}:
        for value in auth.values():
            decode(value)
    elif set(auth) != {'token'} or not re.fullmatch(r'[!-~]+', auth['token']):
        raise ValueError('Unsupported authentication method')
    name = config['context']
    return {
        'apiVersion': 'v1', 'kind': 'Config', 'current-context': name,
        'contexts': [{'name': name, 'context': {'cluster': 'target', 'user': 'publisher',
                                                'namespace': config['namespace']}}],
        'clusters': [{'name': 'target', 'cluster': {'server': config['api_server'],
                                                    'certificate-authority-data': ca}}],
        'users': [{'name': 'publisher', 'user': auth}],
    }


@contextmanager
def credentials(client, target, release, environment):
    config = target.config
    if not environment or not environment.get('api_server'):
        if 'api_server' in config or 'ca_sha256' in config:
            raise ValueError('Encrypted cluster credentials required by the local target')
        yield
        return
    if (not config.get('api_server', '').startswith('https://') or
            config['api_server'] != environment['api_server'] or
            config.get('ca_sha256') != environment['ca_sha256']):
        raise ValueError('Pin api_server and ca_sha256 in the trusted target before deployment')
    response = client.call(target.base + '/releases/' + release + '/kubeconfig/download')
    try:
        cluster = configured()
        directory = cluster.directory if cluster else STATE
        data = unseal(response['sealed_config'], config, directory / 'secrets' / 'deployment.pem')
    except ImportError:
        raise RuntimeError('Install jwcrypto on the deployment host') from None
    except Exception:
        raise ValueError('Unable to verify the encrypted deployment configuration') from None
    previous = target.kube
    with tempfile.TemporaryDirectory(prefix='devops-kube-') as private:
        path = Path(private) / 'config'
        path.touch(mode=0o600, exist_ok=False)
        path.write_text(json.dumps(data))
        target.kube = [*previous, '--kubeconfig=' + str(path)]
        try:
            yield
        finally:
            target.kube = previous
