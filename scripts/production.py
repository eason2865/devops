#!/usr/bin/env python3
"""Roll out one approved production image through an existing Kubernetes canary."""
import argparse
import copy
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import uuid

from deliver import Client, GateRejected, check_environment
from kube import ROOT
from deployment_credentials import credentials

MARK = 'delivery.devops.local/operation'
TERMINAL = ('done', 'rolled_back', 'failed')
NAME = r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?'


POD_REASONS = ('ErrImagePull', 'ImagePullBackOff', 'InvalidImageName', 'ErrImageNeverPull',
               'CrashLoopBackOff', 'CreateContainerConfigError', 'CreateContainerError',
               'RunContainerError', 'OOMKilled', 'Unschedulable')


def pod_issue(pods):
    # Use only Kubernetes status codes, never raw messages or command output.
    for pod in pods:
        meta, status = pod['metadata'], pod.get('status', {})
        role, name = meta.get('labels', {}).get('track'), meta.get('name', '')
        if (meta.get('deletionTimestamp') or role not in ('canary', 'stable') or
                len(name) > 253 or not re.fullmatch(r'[a-z0-9][a-z0-9.-]*', name)):
            continue
        if any(c.get('type') == 'Ready' and c.get('status') == 'True' for c in status.get('conditions', [])):
            continue
        containers = status.get('initContainerStatuses', []) + status.get('containerStatuses', [])
        for container in containers:
            state = container.get('state', {})
            reason = (state.get('waiting') or state.get('terminated') or {}).get('reason')
            if reason in POD_REASONS:
                return f'{role} pod={name} reason={reason}'
        if any(c.get('type') == 'PodScheduled' and c.get('status') == 'False' and
               c.get('reason') == 'Unschedulable' for c in status.get('conditions', [])):
            return f'{role} pod={name} reason=Unschedulable'
    return ''


class HealthFailure(RuntimeError):
    """Bounded operator diagnostics, persisted before a failed Pod is drained."""


class Refused(RuntimeError):
    """A guard failed. Never overwrite a concurrent operator's changes."""


def require(ok, reason):
    if not ok:
        raise Refused(reason)


def fingerprint(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


class Target:
    def __init__(self, config):
        for key in ('namespace', 'stable', 'canary', 'container', 'service'):
            require(re.fullmatch(NAME, config[key]), 'Invalid Kubernetes name: ' + key)
        require(config['stable'] != config['canary'], 'Distinct Deployments required')
        require(re.fullmatch(r'[1-9][0-9]{0,18}', config['project']), 'Expected project ID')
        require(config['context'].strip(), 'Explicit kubectl context required')
        if 'environment_id' in config:
            require(isinstance(config['environment_id'], str)
                    and re.fullmatch(r'[1-9][0-9]{0,18}', config['environment_id']),
                    'Expected a named environment ID')
        self.config = config
        self.issue = ''
        self.timeout = config.get('timeout_seconds', 180)
        self.window = config.get('observe_seconds', 60)
        require(10 <= self.timeout <= 1800 and 5 <= self.window <= 1800, 'Invalid timing')
        self.kube = ['kubectl', '--context=' + config['context'], '-n', config['namespace'],
                     '--request-timeout=10s']
        self.base = '/projects/' + config['project']

    def validate(self, image):
        repo, _, digest = image.partition('@sha256:')
        require(repo == self.config['repository'] and '/' in repo and
                re.fullmatch(r'[a-z0-9.-]+(:[0-9]+)?(/[a-z0-9._-]+)+', repo) and
                re.fullmatch('[a-f0-9]{64}', digest), 'Expected an approved repository and digest')

    def call(self, *args, data=None):
        result = subprocess.run([*self.kube, *args, '-o', 'json'], text=True, input=data,
                                stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=15)
        if result.returncode:
            raise RuntimeError('Kubernetes request failed: ' + ' '.join(args[:2]))
        return json.loads(result.stdout)

    def get(self, role):
        obj = self.call('get', 'deployment/' + self.config[role])
        self.verify_identity(obj, role)
        return obj

    def verify_identity(self, obj, role):
        meta = obj['metadata']
        require(meta['namespace'] == self.config['namespace'] and meta['name'] == self.config[role],
                'Kubernetes object does not match configured namespace and name')

    def container(self, deployment):
        containers = deployment['spec']['template']['spec']['containers']
        for index, container in enumerate(containers):
            if container['name'] == self.config['container']:
                require('httpGet' in container.get('readinessProbe', {}), 'HTTP readiness probe required')
                return index, container
        raise Refused('Configured container not found')

    def identity(self, deployment, role):
        # Never store environment values or credentials in the operation journal.
        obj = copy.deepcopy(deployment)
        _, container = self.container(obj)
        container.pop('image')
        if role == 'canary':
            obj['spec'].pop('replicas')
        return fingerprint([obj['metadata']['uid'], obj['spec']])

    def service(self):
        svc = self.call('get', 'service/' + self.config['service'])
        self.verify_identity(svc, 'service')
        require(svc['spec'].get('selector') and not svc['spec'].get('publishNotReadyAddresses'),
                'Service must route only to ready Pods')
        return svc

    def check_pair(self, stable, canary):
        svc = self.service()
        selector = svc['spec']['selector']
        for role, obj in [('stable', stable), ('canary', canary)]:
            spec = obj['spec']
            labels = spec['template']['metadata']['labels']
            require(not spec.get('paused') and spec['strategy']['type'] == 'RollingUpdate'
                    and spec['selector']['matchLabels'].get('track') == role
                    and labels.items() >= selector.items(), 'Check Deployment tracks and Service selectors')
            self.validate(self.container(obj)[1]['image'])
        require(stable['spec']['replicas'] > 0 and canary['spec']['replicas'] == 0,
                'Expected a live stable Deployment and an idle canary')
        return fingerprint([svc['metadata']['uid'], svc['spec']])

    @staticmethod
    def operation(stable):
        return json.loads(stable['metadata'].get('annotations', {}).get(MARK, '{}'))

    def patch(self, role, obj, changes):
        # Deployment status writes also advance resourceVersion. Retry only
        # when the workload spec, object identity and journal are unchanged.
        for attempt in range(4):
            version = obj['metadata']['resourceVersion']
            check = dict(op='test', path='/metadata/resourceVersion', value=version)
            try:
                self.call('patch', 'deployment/' + self.config[role], '--type=json',
                          '--patch-file=/dev/stdin', data=json.dumps([check, *changes]))
                return
            except RuntimeError:
                latest = self.get(role)
                if (attempt == 3 or latest['metadata']['resourceVersion'] == version or
                        latest['metadata']['uid'] != obj['metadata']['uid'] or
                        latest['spec'] != obj['spec'] or self.operation(latest) != self.operation(obj)):
                    raise
                obj = latest

    def advance(self, previous, new):
        stable = self.get('stable')
        require(self.operation(stable) == previous, 'Operation changed concurrently')
        require(self.identity(stable, 'stable') == new['stable'], 'Stable Deployment drifted')
        i, container = self.container(stable)
        expected = new['image'] if previous.get('phase') in ('promoting', 'report', 'done') else new['before']
        if previous.get('key') != new['key']:
            expected = new['before']
        require(container['image'] == expected, 'Stable image drifted')
        changes = []
        if 'annotations' not in stable['metadata']:
            changes.append(dict(op='add', path='/metadata/annotations', value={}))
        changes.append(dict(op='add', path='/metadata/annotations/' + MARK.replace('/', '~1'),
                            value=json.dumps(new, sort_keys=True)))
        if new['phase'] in ('promoting', 'restoring'):
            image = new['image'] if new['phase'] == 'promoting' else new['before']
            changes.append(dict(op='replace', path=f'/spec/template/spec/containers/{i}/image', value=image))
        self.patch('stable', stable, changes)
        print('Production', self.config['project'], new['release'], new['phase'], flush=True)
        return new

    def scale_canary(self, state, active):
        require(self.operation(self.get('stable')) == state, 'Operation changed concurrently')
        obj = self.get('canary')
        require(self.identity(obj, 'canary') == state['canary'], 'Canary Deployment drifted')
        i, container = self.container(obj)
        pair = (obj['spec']['replicas'], container['image'])
        options = [(0, state['idle']), (1, state['image'])]
        require(pair in options, 'Canary was changed externally')
        replicas, image = options[int(active)]
        if pair != (replicas, image):
            self.patch('canary', obj, [
                dict(op='replace', path=f'/spec/template/spec/containers/{i}/image', value=image),
                dict(op='replace', path='/spec/replicas', value=replicas)])

    def healthy(self, state, active, previous=None):
        svc = self.service()
        labels = svc['spec']['selector']
        # Earlier operation journals pinned only the selector. Preserve
        # rollback for them, and bind new releases to the complete Service spec.
        uid = svc['metadata']['uid']
        require(state['service'] in (fingerprint([uid, svc['spec']]), fingerprint([uid, labels])),
                'Service changed')
        ready = self.call('get', 'endpointslices', '-l', 'kubernetes.io/service-name=' + self.config['service'])
        endpoints = {ep.get('targetRef', {}).get('uid') for item in ready['items']
                     for ep in item.get('endpoints', []) if ep.get('conditions', {}).get('ready')}
        verified = set()
        selector = ','.join(k + '=' + v for k, v in labels.items())
        pods = self.call('get', 'pods', '-l', selector)['items']
        self.issue = pod_issue(pods)
        for role in ('stable', 'canary'):
            obj = self.get(role)
            require(self.identity(obj, role) == state[role], role + ' Deployment drifted')
            if role == 'stable':
                require(self.operation(obj) == (state if previous is None else previous),
                        'Operation changed concurrently')
            desired = obj['spec']['replicas']
            if role == 'canary' and desired != int(active):
                return False
            status = obj.get('status', {})
            if (status.get('observedGeneration') != obj['metadata']['generation'] or
                    any(status.get(k, 0) != desired for k in
                        ('replicas', 'updatedReplicas', 'readyReplicas', 'availableReplicas'))):
                return False
            if role == 'canary':
                expected = state['image'] if active else state['idle']
            else:
                promoted = state['phase'] in ('promoting', 'report', 'done')
                expected = state['image'] if promoted else state['before']
            require(self.container(obj)[1]['image'] == expected, role + ' image drifted')
            serving = [p for p in pods if p['metadata']['labels'].get('track') == role
                       and p['metadata']['uid'] in endpoints and not p['metadata'].get('deletionTimestamp')]
            if len(serving) != desired:
                return False
            for pod in serving:
                if not any(c['name'] == self.config['container'] and c['image'] == expected
                           for c in pod['spec']['containers']):
                    return False
                verified.add(pod['metadata']['uid'])
        # Unknown tracks, endpoints without Pod targets or stale routes must
        # drain before we can count this as a healthy production Service.
        return verified == endpoints

    def wait(self, state, active, observe=False):
        deadline = time.monotonic() + self.timeout
        while not self.healthy(state, active):
            if time.monotonic() >= deadline:
                raise HealthFailure(f'Kubernetes health timeout ({self.timeout}s) {self.issue}'.strip())
            time.sleep(2)
        if observe:
            until = time.monotonic() + self.window
            while time.monotonic() < until:
                time.sleep(2)
                if not self.healthy(state, active):
                    raise HealthFailure(('Readiness lost during observation ' + self.issue).strip())


def eligible(plan):
    if plan.get('source', 'build') == 'build':
        return plan['check_status'] == 'passed'
    return (plan.get('source') == 'external' and plan['check_status'] == 'external'
            and plan.get('permit_id') and not plan.get('run_id')
            and plan.get('environment_id') and plan.get('cd_id') not in (None, '', 'default')
            and plan['image'].partition('@')[2] == plan.get('artifact_digest'))


def approved(client, target, release, *, recovery=False):
    plan = next((p for p in client.entries(target.base + '/releases') if p['id'] == release), None)
    require(plan and plan['target'] == 'production' and plan['status'] == 'approved',
            'Approved production plan required')
    target.validate(plan.get('image', ''))
    config = target.config
    target.environment = check_environment(client, target.base, plan,
                      dict(kind='kubernetes', address=config['context'], namespace=config['namespace'],
                           environment_id=config.get('environment_id', '')), recovery=recovery)
    return plan


def report(client, target, state, action, success, detail):
    event = dict(release_id=state['release'], target='production', image=state['image'],
                 action=action, status='succeeded' if success else 'failed', detail=detail)
    key = '-'.join((state['key'], action, event['status']))
    return client.call(target.base + '/deployments', event, expect=201, key=key)


def run(client, target, release, rollback=False):
    config = target.config
    actor = client.call('/me')['id']
    grants = client.call(target.base)['permissions']
    require({'deployments.report', 'deployments.view', 'release.view'} <= set(grants),
            'Missing publishing permissions')
    # Match the immutable coordinates before contacting Kubernetes. A revoked
    # gate must still allow the original operation to reconcile or roll back.
    plan = approved(client, target, release, recovery=True)
    with credentials(client, target, release, target.environment):
        return execute(client, target, release, rollback, actor, plan)


def target_id(state):
    # Include immutable Kubernetes identities and the original images. A
    # replacement workload must not inherit an interrupted operation.
    return fingerprint({key: state[key] for key in
                        ('scope', 'stable', 'canary', 'service', 'before', 'idle')})


def local_operation(state, *, create=False, adopt=False):
    if adopt:
        require(isinstance(state.get('key'), str) and re.fullmatch('[0-9a-f]{32}', state['key']),
                'Invalid legacy operation ID')
    directory = ROOT / '.local/production/claims'
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    name = fingerprint([state['project'], state['release'], state['actor'], target_id(state)])
    path = directory / name
    if (create or adopt) and not path.exists():
        # A pre-upgrade rollout already owns a random ID in its annotation.
        # Persist that exact ID before reserving, even on a recovery-only path.
        with tempfile.NamedTemporaryFile(dir=directory) as tmp:
            tmp.write((state['key'] if adopt else uuid.uuid4().hex).encode())
            tmp.flush()
            os.fsync(tmp.fileno())
            try:
                os.link(tmp.name, path)
            except FileExistsError:
                pass
            fd = os.open(directory, os.O_RDONLY)
            try:
                os.fsync(fd)
            finally:
                os.close(fd)
    require(path.is_file() and not path.is_symlink(), 'Restore the original production claim journal')
    key = path.read_text()
    require(re.fullmatch('[0-9a-f]{32}', key), 'Corrupt production claim journal')
    if adopt:
        require(key == state['key'], 'Legacy operation conflicts with local production claim')
    return key


def reserve(client, target, state, recovery=False):
    payload = dict(operation_id=state['key'], target_fingerprint=target_id(state), image=state['image'])
    if recovery:
        payload['recovery_only'] = True
    # Use a fresh HTTP request key to recheck gates and previous receipts.
    result = client.call(target.base + '/releases/' + state['release'] + '/claim', payload, expect=201)
    require(result.get('operation_id') == state['key'] and
            result.get('target_fingerprint') == payload['target_fingerprint'], 'Invalid production claim')


def execute(client, target, release, rollback, actor, plan):
    config = target.config
    stable = target.get('stable')
    state = target.operation(stable)
    scope = fingerprint(config)
    if state.get('release') != release or state.get('project') != config['project']:
        require(not rollback and (not state or state['phase'] in TERMINAL), 'Another operation owns this target')
        plan = approved(client, target, release)
        require(eligible(plan), 'An eligible build or active external image permit is required')
        require(not any(d['release_id'] == release and d['target'] == 'production'
                        for d in client.entries(target.base + '/deployments')), 'Plan already executed')
        canary = target.get('canary')
        service = target.check_pair(stable, canary)
        before = target.container(stable)[1]['image']
        require(before != plan['image'], 'Approved image already running')
        new = dict(phase='canary', claimed=True, scope=scope, actor=actor, project=config['project'],
                   release=release, image=plan['image'], before=before, idle=target.container(canary)[1]['image'],
                   stable=target.identity(stable, 'stable'), canary=target.identity(canary, 'canary'), service=service)
        require(target.healthy(new, False, previous=state), 'Existing stable endpoints are unhealthy')
        new['key'] = local_operation(new, create=True)
        reserve(client, target, new)
        state = target.advance(state, new)
    require(state['scope'] == scope and state['image'] == plan['image'] and state['actor'] == actor,
            'Use the original publisher and target configuration')
    next_state = dict(state)
    if state.get('claimed'):
        require(local_operation(state) == state['key'], 'Another operator host owns this release')
    elif state['phase'] not in TERMINAL:
        # A pre-upgrade journal may already have a committed receipt. Replay
        # that receipt instead of asking for a new reservation after rollback.
        records = [d for d in client.entries(target.base + '/deployments')
                   if d['release_id'] == release and d['target'] == 'production']
        if not records:
            closed = not eligible(plan) or plan.get('cd_ready') is False
            local_operation(state, adopt=True)
            reserve(client, target, state, rollback or closed or state['phase'] == 'restoring')
            next_state['claimed'] = True
            if closed and not rollback and state['phase'] != 'restoring':
                next_state.update(phase='restoring', automatic=True)
    if rollback:
        require(state['phase'] in ('canary', 'promoting', 'report', 'done', 'restoring', 'rolled_back'),
                'No rollout to restore')
        if state['phase'] in ('canary', 'promoting'):
            # The durable journal and stable image are written in one patch.
            # Stop here even if the interrupted canary or new stable is healthy.
            next_state.update(phase='restoring', automatic=False, aborted=True)
        if state['phase'] in ('report', 'done'):
            # An uncertain HTTP outcome must not strand a failing release.
            # Report only the explicit rollback, never infer the lost result.
            next_state.update(phase='restoring', automatic=False, unconfirmed=state['phase'] == 'report')
    if next_state != state:
        # Persist adoption and any rollback decision in a single guarded patch.
        state = target.advance(state, next_state)
    if state['phase'] == 'report':
        # The previous process may have stopped before sending the request.
        # Never create a fresh success record from stale observation data.
        target.wait(state, False)
    if state['phase'] in ('canary', 'promoting'):
        try:
            require(eligible(approved(client, target, release)), 'Promotion gate revoked')
            if state['phase'] == 'canary':
                target.scale_canary(state, True)
                target.wait(state, True, observe=True)
                require(eligible(approved(client, target, release)), 'Quality gate revoked')
                state = target.advance(state, dict(state, phase='promoting'))
            # A restart after draining the canary must not wait for it to reappear.
            if target.get('canary')['spec']['replicas']:
                target.wait(state, True)
                target.scale_canary(state, False)
            target.wait(state, False, observe=True)
            state = target.advance(state, dict(state, phase='report'))
        except (Exception, KeyboardInterrupt) as err:
            restoring = dict(state, phase='restoring', automatic=True)
            if isinstance(err, HealthFailure):
                restoring['health_failure'] = str(err)[:400]
            print('Production health or approval failed:',
                  restoring.get('health_failure', type(err).__name__), file=sys.stderr)
            state = target.advance(state, restoring)
    if state['phase'] == 'report':
        # Keep unknown HTTP outcomes pending. Reuse the same key on retry.
        try:
            report(client, target, state, 'deploy', True, 'Canary and stable Service endpoints verified')
        except GateRejected:
            state = target.advance(state, dict(state, phase='restoring', automatic=True))
        else:
            state = target.advance(state, dict(state, phase='done'))
    if state['phase'] == 'restoring':
        target.scale_canary(state, False)
        target.wait(state, False)
        if state.get('aborted'):
            report(client, target, state, 'deploy', False, 'Rollout aborted by publisher. Previous version restored.')
        elif state['automatic']:
            # Keep old journals byte-compatible with their first report.
            failure = state.get('health_failure', 'Production gate or rollout failed')
            report(client, target, state, 'deploy', False, failure + '. Previous version restored.')
        detail = 'Restored ' + state['before']
        if state.get('unconfirmed'):
            detail += '. Previous deployment report unconfirmed.'
        report(client, target, state, 'rollback', True, detail)
        state = target.advance(state, dict(state, phase='failed' if state['automatic'] else 'rolled_back'))
    require(state['phase'] == ('rolled_back' if rollback else 'done'), 'Previous release restored. Submit a new plan.')
    target.wait(state, False)
    print('Verified', state['phase'], state['before'] if rollback else state['image'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('target', type=Path, help='Trusted local target JSON')
    parser.add_argument('release', type=int)
    parser.add_argument('--rollback', action='store_true')
    args = parser.parse_args()
    token = sys.stdin.readline().strip()
    if args.release <= 0 or not token.startswith('pat_'):
        parser.error('Use a positive release ID and pass a publisher PAT on stdin')
    os.umask(0o077)
    folder = ROOT / '.local/production'
    folder.mkdir(parents=True, exist_ok=True)
    with (folder / 'publish.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        run(Client(token), Target(json.loads(args.target.read_text())), str(args.release), args.rollback)


if __name__ == '__main__':
    main()
