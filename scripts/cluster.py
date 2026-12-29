"""Render a TLS Kubernetes installation. No cluster mutations or secret reads."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import tempfile

from kube import CONFIG, ROOT, output


LABEL = r'[a-z0-9](?:[-a-z0-9]{0,61}[a-z0-9])?'
IMAGE = r'[a-z0-9][a-z0-9.-]*(?::[0-9]+)?(?:/[a-z0-9][a-z0-9._-]*)+@sha256:[0-9a-f]{64}'


def dns(value):
    if (len(value) <= 253 and '.' in value and re.search('[a-z]', value) and
            all(re.fullmatch(LABEL, part) for part in value.split('.'))):
        return value
    raise ValueError('Expected a lower-case DNS name without scheme or port')


class Cluster:
    def __init__(self, path):
        config = Path(path).resolve(strict=True)
        params = json.loads(config.read_text())
        self.directory = config.parent
        self.host = dns(params['host'])
        self.database = dns(params['database'])
        self.namespace = params['namespace']
        if not re.fullmatch(LABEL, self.namespace) or not params['context']:
            raise ValueError('Specify the Kubernetes context and namespace')
        self.kube = ['kubectl', '--context=' + params['context'], '-n', self.namespace]
        self.images = {key: params[key] for key in ('backend', 'frontend', 'job')}
        if not all(re.fullmatch(IMAGE, image) for image in self.images.values()):
            raise ValueError('Specify each image by repository and SHA-256 digest')

    def gateway(self):
        # The image and TLS deployment use the same routing and response policy.
        routes = (ROOT / 'frontend/nginx.conf').read_text()
        return f'''server {{
 listen 8443 ssl default_server;
 server_name {self.host};
 if ($host != {self.host}) {{ return 403; }}
 ssl_certificate /etc/devops-tls/tls.crt;
 ssl_certificate_key /etc/devops-tls/tls.key;
 ssl_protocols TLSv1.2 TLSv1.3;
 add_header Strict-Transport-Security "max-age=31536000" always;
''' + routes[routes.index(' root /usr/share/nginx/html;'):]

    def render(self, phase):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            if phase != 'app':
                # Use a content-addressed ConfigMap so concurrent installs cannot
                # replace the inputs of an already queued migration.
                files = [CONFIG / 'init.sh', *sorted((ROOT / 'backend/migrations').glob('*.sql'))]
                digest = hashlib.sha256()
                for source in files:
                    data = source.read_bytes()
                    (directory / source.name).write_bytes(data)
                    digest.update(source.name.encode() + hashlib.sha256(data).digest())
                name = 'devops-schema-' + digest.hexdigest()[:32]
                if phase == 'schema':
                    return output('kubectl', 'create', 'configmap', name, '-n', self.namespace,
                                  '--dry-run=client', '-o', 'yaml',
                                  *['--from-file=' + str(directory / src.name) for src in files])
                migration = (CONFIG / 'migrate.yaml').read_text().replace('devops-schema', name)
                (directory / 'migration.yaml').write_text(migration.replace(
                    'generateName: devops-migrate-', 'name: devops-migrate-check'))
                spec = {'resources': ['migration.yaml'], 'patches': [self.database_patch('init')]}
            else:
                spec = self.application(directory)
            spec['namespace'] = self.namespace
            (directory / 'kustomization.yaml').write_text(json.dumps(spec))
            rendered = output('kubectl', 'kustomize', tmp)
            if phase == 'migrate':
                # Kustomize requires a name. Use create + generateName for retries.
                return rendered.replace('  name: devops-migrate-check\n', '  generateName: devops-migrate-\n', 1)
            return rendered

    def database_patch(self, part):
        kind = 'Job' if part == 'init' else 'Deployment'
        spec = dict(env=[dict(name='DEVOPS_DB_HOST', value=self.database)],
                    volumeMounts=[mount('db-ca', '/run/devops-db')])
        if part == 'api':
            spec['env'].append(dict(name='DEVOPS_PUBLIC_HOST', value=self.host))
        if part == 'worker':
            spec['env'].append(dict(name='DEVOPS_JOB_IMAGE', value=self.images['job']))
        ca = dict(name='db-ca', configMap=dict(name='devops-db-ca'))
        return patch(kind, part, spec, [ca])

    def application(self, directory):
        shutil.copytree(CONFIG, directory / 'base')
        (directory / 'gateway.conf').write_text(self.gateway())
        probe = dict(httpGet=dict(scheme='HTTPS', path='/readyz', port='http',
                                   httpHeaders=[dict(name='Host', value=self.host)]))
        web = dict(readinessProbe=probe, ports=[{'$patch': 'replace'}, dict(name='http', containerPort=8443)],
                   volumeMounts=[mount('tls', '/etc/devops-tls'), mount('gateway', '/etc/nginx/conf.d')])
        volumes = [dict(name='tls', secret=dict(secretName='devops-tls')),
                   dict(name='gateway', configMap=dict(name='devops-gateway'))]
        files = ['base']
        for app, peer, port in [('api', 'web', 8080), ('worker', 'build', 8081)]:
            labels = {'app': 'devops-' + app}
            ingress = {'from': [dict(podSelector=dict(matchLabels={'app': 'devops-' + peer}))],
                       'ports': [dict(protocol='TCP', port=port)]}
            resource = dict(apiVersion='networking.k8s.io/v1', kind='NetworkPolicy',
                            metadata=dict(name='devops-' + app),
                            spec=dict(podSelector=dict(matchLabels=labels),
                                      policyTypes=['Ingress'], ingress=[ingress]))
            files.append(app + '.json')
            (directory / files[-1]).write_text(json.dumps(resource))
        for app in ('api', 'web'):
            files.append(app + '-budget.json')
            budget = dict(apiVersion='policy/v1', kind='PodDisruptionBudget', metadata=dict(name=app),
                          spec=dict(minAvailable=1, selector=dict(matchLabels={'app': 'devops-' + app})))
            (directory / files[-1]).write_text(json.dumps(budget))
        return dict(resources=files, configMapGenerator=[
            dict(name='devops-gateway', files=['default.conf=gateway.conf'])],
            images=[dict(name='devops-' + part, newName=self.images[part].split('@')[0],
                         digest=self.images[part].split('@')[1]) for part in ('frontend', 'backend')],
            patches=[self.database_patch('api'), self.database_patch('worker'),
                     patch('Deployment', 'web', web, volumes),
                     dict(target=dict(kind='Service', name='web'), patch=json.dumps([
                         dict(op='replace', path='/spec/ports', value=[
                             dict(name='https', port=443, targetPort='http')])]))])


def mount(name, path):
    return dict(name=name, mountPath=path, readOnly=True)


def patch(kind, name, fields, volumes):
    # Strategic merge by name keeps security contexts and probe timings from base.
    pod = dict(containers=[dict(name=name, **fields)], volumes=volumes)
    spec = dict(template=dict(spec=pod))
    if name in ('api', 'web'):
        spec['replicas'] = 2
        pod['topologySpreadConstraints'] = [dict(
            maxSkew=1, topologyKey='kubernetes.io/hostname', whenUnsatisfiable='ScheduleAnyway',
            labelSelector=dict(matchLabels={'app': 'devops-' + name}))]
        pod['containers'][0]['lifecycle'] = dict(preStop=dict(sleep=dict(seconds=5)))
    if name == 'worker':
        # A ReadWriteOnce delivery claim may have to move to another node.
        spec['strategy'] = {'$patch': 'replace', 'type': 'Recreate'}
    resource = dict(apiVersion='apps/v1' if kind == 'Deployment' else 'batch/v1',
                    kind=kind, metadata=dict(name=name), spec=spec)
    target = dict(kind=kind)
    if kind == 'Deployment':
        target['name'] = name
    return dict(target=target, patch=json.dumps(resource))


def configured():
    return Cluster(os.environ['DEVOPS_CLUSTER_CONFIG']) if 'DEVOPS_CLUSTER_CONFIG' in os.environ else None


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('config', type=Path)
    parser.add_argument('phase', choices=['schema', 'migrate', 'app'])
    args = parser.parse_args()
    print(Cluster(args.config).render(args.phase))
