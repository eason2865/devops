#!/usr/bin/env python3
"""Upgrade or restore an existing, operator-controlled Helm release."""
import json
import os
from pathlib import Path
import tempfile

import production as prod
from helm_cli import Helm
from production import fingerprint, require


def persist(path, state, phase, **updates):
    """Journal intent before changing the cluster or posting a receipt."""
    state.update(phase=phase, **updates)
    with tempfile.NamedTemporaryFile(dir=path.parent, mode='w', delete=False) as tmp:
        json.dump(state, tmp, sort_keys=True)
        tmp.flush()
        os.fsync(tmp.fileno())
    os.replace(tmp.name, path)
    fd = os.open(path.parent, os.O_RDONLY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
    print('Helm', state['project'], state['release'], phase, flush=True)


def marker(state):
    # The cluster label is public. Never use the claim ID itself as a label.
    return fingerprint(state['key'])[:32]


def same_revision(current, original):
    return (current['status'] == 'deployed' and current['revision'] == original['revision']
            and current['chart'] == original['chart'] and current['version'] == original['version']
            and current['manifest'] == original['manifest'] and current['image'] == original['image'])


def owned_revision(current, state):
    bound = state['binding']
    return (current['revision'] == bound['revision'] + 1
            and current['manifest'] == bound['rendered'] and current['image'] == state['image']
            and current['chart'] == bound['chart'] and current['version'] == bound['next_version']
            and (current['status'] != 'deployed' or current['description'] == 'devops-' + marker(state))
            and current['operation_id'] == marker(state))


def restored_revision(current, bound):
    return (current['revision'] == bound['revision'] + 2 and current['status'] == 'deployed'
            and current['chart'] == bound['chart'] and current['version'] == bound['version']
            and current['manifest'] == bound['manifest'] and current['image'] == bound['image']
            and current['description'] == 'Rollback to ' + str(bound['revision']))


class HelmTarget(prod.Target):
    """Deploy an approved Helm upgrade, preview the change or roll back its revision."""
    helm = True

    def container(self, deployment):
        spec = deployment['spec']['template']['spec']
        require(len(spec['containers']) == 1 and not spec.get('initContainers'),
                'Expected a Helm Deployment with one container and no init containers')
        return super().container(deployment)

    def resources(self, bound=None):
        dep, svc = self.get('stable'), self.service()
        for obj, key in ((dep, 'deployment_uid'), (svc, 'service_uid')):
            meta = obj['metadata']
            labels, annotations = meta.get('labels', {}), meta.get('annotations', {})
            require(labels.get('app.kubernetes.io/managed-by') == 'Helm'
                    and annotations.get('meta.helm.sh/release-name') == self.config['helm']['release']
                    and annotations.get('meta.helm.sh/release-namespace') == self.config['namespace']
                    and not annotations.get(prod.MARK), 'Expected a Helm-managed target')
            if bound:
                require(meta['uid'] == bound[key], 'Helm target was replaced')
        return dep, svc

    def snapshot(self, bound=None):
        dep, svc = self.resources(bound)
        return dict(deployment_uid=dep['metadata']['uid'], service_uid=svc['metadata']['uid'],
                    stable=self.identity(dep, 'stable'), service=self.check_rolling(dep),
                    image=self.container(dep)[1]['image'])

    def verify(self, snapshot, observe=False):
        self.wait(dict(snapshot, phase='done'), False, observe=observe)

    def preflight(self, helm, plan):
        current = helm.current()
        require(current['status'] == 'deployed' and current['chart'] == plan['helm']['chart'],
                'Expected an existing deployed revision of the approved chart')
        live = self.snapshot()
        require(live['image'] == current['image'], 'Live image differs from Helm history')
        self.verify(live)
        rendered = helm.prepare(plan['image'])
        require(rendered != current['manifest'], 'Rendered manifest is unchanged')
        return dict(live, revision=current['revision'], manifest=current['manifest'], chart=current['chart'],
                    version=current['version'], next_version=plan['helm']['version'],
                    rendered=rendered, scope=fingerprint(self.config))

    def deploy(self, client, release, actor, plan, rollback, preview):
        directory = prod.ROOT / '.local/production/claims'
        path = directory / f"helm-{self.config['project']}-{release}.json"
        require(not path.is_symlink(), 'Expected a regular Helm journal')
        with tempfile.TemporaryDirectory(prefix='devops-helm-') as tmp:
            helm = Helm(self, plan['helm'], Path(tmp))
            if preview or not path.exists():
                require(not rollback, 'Restore the original Helm journal before rolling back')
                current = prod.approved(client, self, release)
                require(prod.eligible(current), 'Release gate closed')
                require(not any(d['release_id'] == release for d in client.entries(self.base + '/deployments')),
                        'Plan already executed')
                bound = self.preflight(helm, plan)
                if preview:
                    print('Release', plan['helm']['release'], 'revision', bound['revision'])
                    print('Image', bound['image'], '->', plan['image'])
                    print('Manifest sha256', bound['manifest'], '->', bound['rendered'])
                    return
                state = dict(project=self.config['project'], actor=actor, release=release,
                             image=plan['image'], rollout_strategy='helm', binding=bound)
                state['key'] = prod.local_operation(state, create=True)
                persist(path, state, 'prepared')
            else:
                state = json.loads(path.read_text())
                require(state['project'] == self.config['project'] and state['actor'] == actor
                        and state['release'] == release and state['image'] == plan['image']
                        and state['rollout_strategy'] == 'helm'
                        and state['binding']['scope'] == fingerprint(self.config)
                        and prod.local_operation(state) == state['key'],
                        'Use the original publisher, Helm target and journal')
            self.reconcile(client, helm, state, path, rollback)

    def reconcile(self, client, helm, state, path, rollback):
        bound = state['binding']
        current = helm.current()
        self.resources(bound)
        if state['phase'] == 'prepared':
            if same_revision(current, bound):
                require(not rollback, 'No Helm change to restore')
                # The prior process might already have committed revision N+1.
                # Render only if we still need to update revision N.
                if not helm.prepared:
                    require(helm.prepare(state['image']) == bound['rendered'],
                            'Helm preview changed since the original claim')
                prod.reserve(client, self, state)
                require(self.snapshot(bound) == {k: bound[k] for k in
                        ('stable', 'service', 'image', 'deployment_uid', 'service_uid')},
                        'Live Helm target changed during reservation')
                self.verify(bound)
                def revalidate():
                    # Both readiness checks and server-side rendering can take
                    # minutes. Recheck the claim with a fresh HTTP key last.
                    require(same_revision(helm.current(), bound), 'Helm revision changed during reservation')
                    require(self.healthy(dict(bound, phase='done'), False), 'Original Helm target changed')
                    prod.reserve(client, self, state)

                try:
                    helm.upgrade(state['image'], marker(state), before_write=revalidate)
                except RuntimeError:
                    # A timeout may hide a committed revision. Only recover a
                    # change bearing our marker and the approved manifest.
                    current = helm.current()
                    if not owned_revision(current, state):
                        raise
                else:
                    current = helm.current()
            require(owned_revision(current, state), 'Unexpected revision after Helm upgrade')
            if current['status'] == 'failed' or rollback:
                persist(path, state, 'restoring', failure='Helm upgrade failed or aborted', manual=rollback)
            else:
                require(current['status'] == 'deployed', 'Helm operation pending. Check the operator and retry.')
                persist(path, state, 'observing', active=self.snapshot(bound))

        if rollback and state['phase'] in ('observing', 'report', 'done'):
            persist(path, state, 'restoring', manual=True,
                    failure='Helm upgrade aborted' if state['phase'] == 'observing' else '',
                    unconfirmed=state['phase'] == 'report')

        if state['phase'] in ('observing', 'report', 'done'):
            require(owned_revision(current, state) and current['status'] == 'deployed',
                    'Helm revision changed after the upgrade')
            active = state['active']
            require(active['image'] == state['image'], 'Live image differs from the approved digest')
            try:
                self.verify(active, observe=state['phase'] == 'observing')
            except prod.HealthFailure as exc:
                if state['phase'] != 'observing':
                    raise
                persist(path, state, 'restoring', manual=False, failure=str(exc))
            else:
                require(helm.current() == current, 'Helm revision changed during verification')
                if state['phase'] == 'observing':
                    persist(path, state, 'report')
                if state['phase'] == 'report':
                    try:
                        prod.report(client, self, state, 'deploy', True,
                                    f"Helm revision {current['revision']} and Service endpoints verified")
                    except prod.GateRejected:
                        persist(path, state, 'restoring', manual=False, failure='Production gate closed')
                    else:
                        persist(path, state, 'done')

        if state['phase'] in ('restoring', 'rolled_back', 'failed'):
            self.restore(client, helm, state, path)
        require(state['phase'] == ('rolled_back' if rollback else 'done'),
                'Previous Helm revision restored. Submit a new plan.')
        print('Verified Helm', state['phase'])

    def restore(self, client, helm, state, path):
        bound = state['binding']
        current = helm.current()
        if state['phase'] == 'restoring' and owned_revision(current, state):
            self.resources(bound)
            if 'active' in state:
                require(self.snapshot(bound) == state['active'], 'Live target changed before Helm rollback')
            helm.rollback(bound['revision'], expected=bound['manifest'])
            current = helm.current()
        require(restored_revision(current, bound), 'Unverified Helm rollback. Check revision history.')
        self.verify(bound)
        require(helm.current() == current, 'Helm revision changed during recovery')
        if state['phase'] != 'restoring':
            return
        if state['failure']:
            prod.report(client, self, state, 'deploy', False, state['failure'] + '. Previous revision restored.')
        detail = f"Restored Helm revision {bound['revision']} as {current['revision']}"
        if state.get('unconfirmed'):
            detail += '. Previous deployment report unconfirmed.'
        prod.report(client, self, state, 'rollback', True, detail)
        persist(path, state, 'rolled_back' if state['manual'] else 'failed')


if __name__ == '__main__':
    prod.main(HelmTarget)
