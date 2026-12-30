"""Run Helm for one existing, operator-bound Kubernetes release."""
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess

from production import require


def _stage(source, destination, expected, limit):
    # Use the exact bytes we checked, even if the operator rotates the originals.
    require(Path(source).is_absolute(), 'Helm inputs require absolute paths')
    try:
        fd = os.open(source, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
        with os.fdopen(fd, 'rb') as stream:
            require(stat.S_ISREG(os.fstat(fd).st_mode), 'Expected a regular Helm input')
            data = stream.read(limit + 1)
        require(len(data) <= limit, 'Helm input exceeds its size limit')
        require('sha256:' + hashlib.sha256(data).hexdigest() == expected, 'Helm input digest mismatch')
        with os.fdopen(os.open(destination, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), 'wb') as output:
            output.write(data)
    except OSError:
        raise RuntimeError('Could not stage the trusted Helm inputs') from None


class Helm:
    def __init__(self, target, binding, workspace):
        self.target = target
        self.binding = binding
        self.release = binding['release']
        self.chart = workspace / 'chart.tgz'
        self.values = workspace / 'values.yaml'
        self.prepared = None
        self.next_revision = None
        require(re.fullmatch(r'[a-z0-9][a-z0-9-]{0,52}', self.release)
                and re.fullmatch(r'[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*)*', binding['image_key']),
                'Invalid Helm release or image key')
        self.command = ['helm', '--kube-context=' + target.config['context'],
                        '--namespace=' + target.config['namespace']]
        self.command.extend(arg for arg in target.kube if arg.startswith('--kubeconfig='))

    def _run(self, command, data=None, *, action='Helm'):
        # Never expose Helm output, rendered values or command lines on errors.
        # HELM_KUBE*, HELM_DRIVER and other ambient Helm options must not
        # redirect a release to another cluster or storage backend.
        env = {k: v for k, v in os.environ.items() if not k.startswith('HELM_')}
        try:
            return subprocess.run(command, input=data, stdin=subprocess.DEVNULL if data is None else None,
                                  capture_output=True, env=env,
                                  check=True, timeout=self.target.timeout + 15).stdout
        except subprocess.TimeoutExpired:
            raise RuntimeError(action + ' timed out. Verify the release before retrying.') from None
        except (OSError, subprocess.SubprocessError):
            raise RuntimeError(action + ' failed. Check the tools, target and permissions.') from None

    def _json(self, *args):
        action = 'Helm preview' if '--dry-run=server' in args else 'Helm ' + args[0]
        try:
            return json.loads(self._run([*self.command, *args, '-o', 'json'], action=action))
        except ValueError:
            raise RuntimeError('Invalid Helm response') from None

    def _inspect(self, manifest):
        # kubectl emits consecutive JSON objects for a multi-document input.
        # Reject extra objects, duplicate kinds and cross-namespace targets.
        raw = self._run([*self.target.kube, 'create', '--dry-run=client', '--validate=false',
                         '-f', '-', '-o', 'json'], manifest, action='Helm manifest validation')
        try:
            objects = {}
            decoder = json.JSONDecoder()
            text = raw.decode().lstrip()
            while text:
                obj, end = decoder.raw_decode(text)
                key = (obj['apiVersion'], obj['kind'])
                require(key not in objects and len(objects) < 2, 'Unexpected Helm resources')
                objects[key] = obj
                text = text[end:].lstrip()
            deployment = objects['apps/v1', 'Deployment']
            service = objects['v1', 'Service']
            self.target.verify_identity(deployment, 'stable')
            self.target.verify_identity(service, 'service')
            spec = deployment['spec']
            selector = service['spec']['selector']
            require(not spec.get('paused') and spec.get('replicas', 1) > 0
                    and spec.get('strategy', {}).get('type', 'RollingUpdate') == 'RollingUpdate'
                    and selector and not service['spec'].get('publishNotReadyAddresses')
                    and spec['template']['metadata']['labels'].items() >= selector.items(),
                    'Expected a live rolling Deployment and a matching Service')
            image = self.target.container(deployment)[1]['image']
            self.target.validate(image)
        except (KeyError, AttributeError, TypeError, ValueError):
            raise RuntimeError('Invalid Helm Deployment or Service manifest') from None
        return hashlib.sha256(manifest).hexdigest(), image

    def _stored(self, revision):
        require(type(revision) is int and revision > 0, 'Invalid Helm revision')
        raw = self._run([*self.command, 'get', 'manifest', self.release, '--revision', str(revision)],
                        action='Helm manifest lookup')
        # Helm get manifest appends one newline to the exact stored text.
        return self._inspect(raw.removesuffix(b'\n'))

    def current(self):
        meta = self._json('get', 'metadata', self.release)
        require(meta['name'] == self.release and meta['namespace'] == self.target.config['namespace'],
                'Unexpected Helm release')
        manifest, image = self._stored(meta['revision'])
        history = self._json('history', self.release, '--max', '1')
        require(len(history) == 1 and history[0]['revision'] == meta['revision']
                and history[0]['status'] == meta['status']
                and history[0]['chart'] == meta['chart'] + '-' + meta['version'],
                'Helm release changed while reading its revision')
        if self.next_revision is None:
            self.next_revision = meta['revision'] + 1
        # Helm overwrites the description with a diagnostic on failed upgrades.
        # The release label remains available for recovery in that case.
        description = history[0].get('description', '')
        if not re.fullmatch(r'devops-[a-f0-9]{32}|Rollback to [1-9][0-9]*', description):
            description = ''
        return dict(revision=meta['revision'], status=meta['status'], chart=meta['chart'],
                    version=meta['version'], description=description, manifest=manifest, image=image,
                    operation_id=meta.get('labels', {}).get('devops-operation', ''))

    def _upgrade(self, image, *options):
        result = self._json('upgrade', self.release, str(self.chart), '--values', str(self.values),
                            '--set-string', self.binding['image_key'] + '=' + image,
                            '--reset-values', '--no-hooks', '--history-max', '0',
                            '--timeout', f'{self.target.timeout}s', *options)
        chart = result['chart']['metadata']
        require(result['name'] == self.release and result['namespace'] == self.target.config['namespace']
                and chart['name'] == self.binding['chart'] and chart['version'] == self.binding['version'],
                'Helm release, chart or version mismatch')
        # A concurrent upgrade can render identical content at a different revision.
        if self.next_revision is None:
            self.next_revision = result['version']
        require(result['version'] == self.next_revision, 'Unexpected Helm revision during upgrade')
        manifest, rendered = self._inspect(result['manifest'].encode())
        require(rendered == image, 'Helm chart did not apply the approved image')
        return manifest

    def prepare(self, image):
        self.target.validate(image)
        _stage(self.target.config['chart_file'], self.chart, self.binding['chart_digest'], 16 << 20)
        _stage(self.target.config['values_file'], self.values, self.binding['values_digest'], 1 << 20)
        digest = self._upgrade(image, '--dry-run=server')
        self.prepared = (image, digest)
        return digest

    def upgrade(self, image, operation_id, *, before_write=None):
        require(self.prepared and self.prepared[0] == image and re.fullmatch('[a-f0-9]{32}', operation_id),
                'Expected a prepared Helm upgrade and a valid operation ID')
        # Helm renders again for every invocation. Catch unstable templates
        # before writing and check the persisted result independently below.
        require(self._upgrade(image, '--dry-run=server') == self.prepared[1],
                'Helm preview changed. Use a deterministic chart and verify the release.')
        if before_write is not None:
            before_write()
        digest = self._upgrade(image, '--description', 'devops-' + operation_id,
                               '--labels', 'devops-operation=' + operation_id)
        require(digest == self.prepared[1], 'Helm upgrade differed from its preview')

    def rollback(self, revision, expected=None):
        digest, _ = self._stored(revision)
        require(expected is None or digest == expected, 'Helm rollback manifest changed')
        self._run([*self.command, 'rollback', self.release, str(revision), '--no-hooks',
                   '--history-max', '0', '--timeout', f'{self.target.timeout}s'], action='Helm rollback')
