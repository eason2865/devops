#!/usr/bin/env python3
"""Promote approved artifacts. Packaging uses the local operator’s image definitions."""
import argparse
import fcntl
import html
from http.client import HTTPConnection, HTTPSConnection, HTTPException
import ssl
import io
import json
import re
import sys
import time
import uuid
import zipfile

import runner
import kube as stack


class GateRejected(RuntimeError):
    """A definitive promotion rejection, distinct from an unknown HTTP outcome."""


class GatewayUnavailable(RuntimeError):
    """A temporary gateway failure on a read-only request."""


class Client:
    """Use direct loopback HTTP or the configured TLS gateway. No redirects, proxies or token-bearing command lines."""
    def __init__(self, token=None):
        self.token = token
        self.cookie = ''

    def call(self, path, data=None, *, method=None, expect=200, key=None):
        prefix = '/openapi' if self.token else '/api'
        headers = {'Content-Type':'application/json','Idempotency-Key':key or str(uuid.uuid4())}
        if self.token:
            headers['Authorization'] = 'Bearer ' + self.token
        else:
            headers['X-Requested-With'] = 'fetch'
            if self.cookie:
                headers['Cookie'] = self.cookie
        cluster = runner.CLUSTER
        if cluster:
            context = ssl.create_default_context(cafile=str(cluster.directory / 'gateway-ca.crt'))
            conn = HTTPSConnection(cluster.host, context=context, timeout=15)
        else:
            conn = HTTPConnection('127.0.0.1', stack.PORT, timeout=15)
        try:
            conn.request(method or ('GET' if data is None else 'POST'), prefix+path,
                         json.dumps(data).encode() if data is not None else None, headers)
            with conn.getresponse() as res:
                if res.status != expect:
                    if res.status in (403, 409) and path.endswith(('/deployments', '/download', '/claim')):
                        try:
                            code = json.loads(res.read(8192))['error']['code']
                        except (ValueError, KeyError, TypeError):
                            code = None
                        if code == 'batch_stale':
                            raise Refused('An earlier wave was redeployed. Request a new release before starting another deployment.')
                        if code == 'batch_blocked':
                            raise Refused('Finish all release plan approvals and verify successful deployments in every preceding wave.')
                        if code == 'not_publisher':
                            raise Refused('Check the approved publisher list, current deployment permissions and original operator account.')
                        if code == 'deployment_window_not_open':
                            raise Refused('Deployment window has not opened. Retry during the approved window.')
                        if code == 'deployment_window_closed':
                            raise Refused('Deployment window has closed. Submit a new request.')
                        if code == 'admission_required':
                            raise Refused('Use the account that downloaded this approved staging release.')
                        if path.endswith('/deployments') and code in (
                                'check_required', 'check_failed', 'bundle_expired', 'delivery_changed',
                                'external_image_unavailable'):
                            raise GateRejected(code)
                    detail = f'{prefix}{path} HTTP {res.status}, expected {expect}, request {res.getheader("X-Request-ID")}'
                    if data is None and method in (None, 'GET') and res.status in (502, 503, 504):
                        raise GatewayUnavailable(detail)
                    raise RuntimeError(detail)
                if path == '/auth/login':
                    self.cookie = res.getheader('Set-Cookie','').split(';',1)[0]
                if res.status >= 400 or res.status == 204:
                    return None
                if res.headers.get_content_type() == 'application/zip':
                    data = res.read((2 << 20)+1)
                    if len(data) > 2 << 20:
                        raise ValueError('Oversized ZIP')
                    return data
                return json.load(res)['data']
        finally:
            conn.close()

    def entries(self,path):
        cursor = ''
        while True:
            page = self.call(path + ((('&' if '?' in path else '?') + 'cursor=' + cursor) if cursor else ''))
            yield from page['items']
            cursor = page['next_cursor']
            if not cursor:
                return


def validate_images(report, page, *, rollback):
    # Both old image receipts and new bundle receipts are bound to the exact
    # manifest the reviewer approved. Never materialize an unverified bundle.
    expected = dict(report)
    expected.pop('artifact_digest')
    manifest = re.search(rb'<pre>(.*?)</pre>', page, re.S)
    if not manifest or json.loads(html.unescape(manifest[1].decode())) != expected:
        raise ValueError('Image manifest mismatch')
    if 'bundle_digest' in report:
        tag = report['tag']
        if (not re.fullmatch(r'ci-[a-f0-9]{12}-[0-9]+-[a-f0-9]{6}', tag)
                or not re.fullmatch(r'sha256:[a-f0-9]{64}', report['bundle_digest'])):
            raise ValueError('Invalid build receipt')
        if rollback:
            # Restoring the previous release must not require repackaging this one.
            return {name: f'devops-{name}:{tag}' for name in stack.PARTS}
        images = runner.materialize(report)
        if set(images) != set(stack.PARTS):
            raise ValueError('Unexpected bundle outputs')
    else:
        images = report['images']
        if set(images) != set(stack.WORKLOADS):
            raise ValueError('Unexpected legacy build outputs')
    refs = {}
    for name, image in images.items():
        ref = image['ref']
        if not re.fullmatch(f'devops-{name}:ci-[a-f0-9]{{12}}-[0-9]+-[a-f0-9]{{6}}', ref):
            raise ValueError('Invalid image name')
        if 'tag' in report and ref != f"devops-{name}:{report['tag']}":
            raise ValueError('Unexpected image tag')
        if runner.image_id(ref) != image['id']:
            raise ValueError('Approved image has changed')
        refs[name] = ref
    return refs


class Refused(ValueError):
    """Preconditions or an unresolved operation prevented an attempted rollout."""


def approvals_in_order(levels, roster, votes):
    """Consume each vote exactly once, following the submitted level order."""
    if not isinstance(levels, list) or not 2 <= len(levels) <= 5 or len(roster) > 20:
        return False
    remaining = roster.copy()
    offset = 0
    for level in levels:
        if not isinstance(level, dict) or level.get('mode') not in ('any', 'all'):
            return False
        members = level.get('approver_ids')
        if not isinstance(members, list) or not members:
            return False
        for member in members:
            if not isinstance(member, str) or member not in remaining:
                return False
            remaining.remove(member)
        end = offset + (len(members) if level['mode'] == 'all' else 1)
        if end > len(votes) or any(v['reviewed_by'] not in members for v in votes[offset:end]):
            return False
        offset = end
    return not remaining and offset == len(votes)


def check_approvals(plan, environment):
    """Check the frozen votes against the bound environment before a new deployment."""
    mode = environment.get('approval_mode', 'project')
    if mode != plan.get('approval_mode', 'project'):
        raise Refused('The approval policy has changed')
    if mode == 'project':
        return
    roster = {p['id'] for p in environment['approvers']}
    votes = plan.get('reviews', [])
    voters = {vote['reviewed_by'] for vote in votes}
    if (not voters or len(voters) != len(votes) or plan['created_by'] in voters
            or roster != {p['id'] for p in plan.get('approvers', [])}
            or not voters <= roster or any(vote['decision'] != 'approved' for vote in votes)):
        raise Refused('Missing or inconsistent designated approvals')
    if mode == 'sequential':
        levels = plan.get('approval_levels')
        if levels != environment.get('approval_levels') or not approvals_in_order(levels, roster, votes):
            raise Refused('Missing or out-of-order approval levels')
    elif not (mode == 'any' and len(voters) == 1 or mode == 'all' and voters == roster):
        raise Refused('Missing or inconsistent designated approvals')


def publisher_ids(record):
    roster = record.get('publishers', [])
    if (not isinstance(roster, list) or len(roster) > 20
            or not all(isinstance(p, dict) and isinstance(p.get('id'), str)
                       and re.fullmatch(r'[1-9][0-9]{0,18}', p['id']) for p in roster)):
        raise Refused('Invalid environment publisher list')
    ids = [p['id'] for p in roster]
    if len(set(ids)) != len(ids):
        raise Refused('Duplicate environment publisher')
    return ids


def check_environment(client, base, plan, destination, *, recovery=False):
    """Only a trusted operator supplies coordinates. Never run a target from the API."""
    environment_id = plan.get('environment_id', '')
    named = plan.get('cd_id', 'default') != 'default'
    if (named != bool(environment_id) or destination.get('environment_id', '') != environment_id
            or (not recovery and (plan.get('cd_ready', not named) is not True))):
        raise Refused('The approved CD pipeline or target environment has changed')
    if not named:
        if not recovery:
            if publisher_ids(plan):
                raise Refused('A restricted release requires a named CD pipeline')
            check_approvals(plan, {})
        return
    item = next((e for e in client.entries(base+'/environments') if e['id'] == environment_id), None)
    if (not item or item['target'] != plan['target'] or
            any(item[key] != destination[key] for key in ('kind', 'address', 'namespace'))):
        raise Refused('The approved environment does not match the operator target')
    # The environment may have been disabled since a successful deployment.
    # Only restoration/reconciliation may use its immutable coordinates then.
    if not recovery and (not item['enabled'] or item['version'] != plan['environment_version']
                         or item['name'] != plan['environment_name']):
        raise Refused('The approved environment is disabled or has changed')
    if not recovery:
        allowed = publisher_ids(plan)
        if allowed != publisher_ids(item):
            raise Refused('The approved environment publisher list has changed')
        if allowed and client.call('/me')['id'] not in allowed:
            raise Refused('The operator is not an approved publisher for this environment')
        check_approvals(plan, item)
    return item


def staging_target(project, kind, plan, site_target):
    if kind == 'stack':
        if stack.PROJECT != 'devops' or stack.KUBE != ['kubectl', '--context', 'docker-desktop', '-n', 'devops']:
            raise Refused('Local promotion requires docker-desktop/devops')
        return dict(kind='kubernetes', address='docker-desktop', namespace='devops',
                    environment_id=plan.get('environment_id', ''))
    if (kind != 'site' or not site_target or site_target.get('project') != project
            or site_target.get('kind') not in ('kubernetes', 'vm') or not site_target.get('address')
            or 'namespace' not in site_target
            or (site_target['kind'] == 'kubernetes') != bool(site_target['namespace'])):
        raise Refused('A site adapter must explicitly bind this project and destination')
    if (site_target['kind'], site_target['address'], site_target['namespace']) == (
            'kubernetes', 'docker-desktop', 'devops'):
        raise Refused('The local DevOps namespace is reserved for stack deployments')
    return site_target


def read_after_rollout(client, path):
    """The gateway can be ready before the new API is reachable through it."""
    for attempt in range(3):
        try:
            return client.call(path)
        except ssl.SSLError:
            raise
        except (ConnectionError, TimeoutError, HTTPException, GatewayUnavailable):
            if attempt == 2:
                raise
            time.sleep(attempt + 1)


def restore_previous(client, base, state):
    """Called under deploy.lock. Resume only changes owned by this rollout."""
    before, ids = state['before'], state['previous_ids']
    refs = stack.current(before)
    live = stack.templates()
    if any(template not in (before[key], state['after'][key]) for key, template in live.items()):
        raise Refused('Workloads have drifted. Reconcile the saved templates before retrying.')
    if live != before:
        if any(runner.image_id(ref) != ids[key] for key, ref in refs.items()):
            raise Refused('Previous images have changed')
        stack.rollout(refs, ids, before, expected=live)
    else:
        for app in stack.WORKLOADS.values():
            stack.wait('deployment/' + app)
        stack.verify(refs, ids)
    stack.wait_web()
    read_after_rollout(client, base)


def recover(client, base, journal, pending):
    # A process may die between cluster verification and writing the final receipt.
    with (stack.STATE/'deploy.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        stack.check_local()
        intent = json.loads(journal.read_text())
        require_original_actor(client, intent['receipt'])
        if 'restore_error' in intent:
            restore_previous(client, base, intent)
            receipt = intent['receipt']
            receipt['event'].update(status='failed', detail=intent['restore_error'] + '. Previous workloads restored.')
            runner.save(pending, receipt)
            journal.unlink()
            return True
        live = stack.templates()
        if live == intent['before']:
            journal.unlink()
            return False
        if live != intent['after']:
            raise Refused('Interrupted deployment has drifted. Reconcile the saved Pod templates before retrying.')
        stack.verify(intent['refs'], intent['ids'])
        stack.wait_web()
        read_after_rollout(client, base)
        save_verified(pending, intent)
        journal.unlink()
        return True


def rollout(client, base, refs, state_path, rollback, journal, receipt):
    with (stack.STATE/'deploy.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        stack.check_local()
        snapshot = stack.templates()
        old = stack.current(snapshot)
        old_ids = {k: runner.image_id(v) for k,v in old.items()}
        stack.verify(old, old_ids)
        template = snapshot
        if rollback:
            prior = json.loads(state_path.read_text())
            if old != stack.workload_values(refs) or prior['refs'] == old:
                raise Refused('Cannot roll back an unrelated deployment')
            refs = prior['refs']
            ids = prior['ids']
            # Older receipts contain only image identities.
            template = prior.get('templates', snapshot)
            if any(runner.image_id(refs[k]) != ids[k] for k in refs):
                raise ValueError('Previous images have changed')
        else:
            if old == stack.workload_values(refs):
                raise Refused('Release already running')
            runner.save(state_path, dict(refs=old, ids=old_ids, templates=snapshot))
            ids = {k: runner.image_id(v) for k,v in refs.items()}
        info = 'Kubernetes · ' + ', '.join(f'{k}={v}' for k,v in refs.items())
        receipt['event'].update(status='succeeded', detail=info)
        intent = dict(before=snapshot, previous_ids=old_ids, after=stack.desired_templates(refs, template),
                      refs=refs, ids=ids, receipt=receipt)
        runner.save(journal, intent)
        try:
            stack.rollout(refs, ids, template, expected=snapshot)
            stack.wait_web()
            read_after_rollout(client, base)
        except Exception as err:
            # Persist the direction before attempting compensation. A second
            # failure must never turn a retry into another forward rollout.
            intent['restore_error'] = type(err).__name__
            runner.save(journal, intent)
            raise


def require_original_actor(client, receipt):
    if 'actor' not in receipt:
        return
    actor = read_after_rollout(client, '/me')['id']
    if receipt['actor'] != actor:
        raise Refused('Use the original publisher account to reconcile this operation')


def save_verified(path, intent):
    receipt = intent['receipt']
    if receipt['event']['action'] == 'deploy' and 'previous_ids' in intent:
        receipt['restore'] = {k: intent[k] for k in ('before', 'after', 'previous_ids')}
    runner.save(path, receipt)


def restore_rejected(client, base, path, pending):
    # Reconcile a definitive refusal even if we crashed while restoring. Never
    # overwrite a later rollout or an operator edit that no longer matches.
    with (stack.STATE/'deploy.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        stack.check_local()
        restore_previous(client, base, pending['restore'])
    pending['event'].update(status='failed', detail='Deployment gate rejected promotion. Previous workloads restored.')
    pending['key'] = str(uuid.uuid4())
    del pending['restore'], pending['rejected']
    runner.save(path, pending)


def submit_receipt(client, base, path):
    # A dropped HTTP response must not force the deployment to run again.
    pending = json.loads(path.read_text())
    require_original_actor(client, pending)
    while True:
        if pending.get('rejected'):
            restore_rejected(client, base, path, pending)
        try:
            result = client.call(base+'/deployments', pending['event'], key=pending['key'], expect=201)
            break
        except GateRejected:
            if 'restore' not in pending:
                raise
            pending['rejected'] = True
            runner.save(path, pending)
    path.unlink()
    if pending['event']['status'] == 'failed':
        raise RuntimeError('Deployment failed and the result was reported. ' + pending['event']['detail'])
    return result


def verify_source(client, base, project, report, expected_sha):
    """Keep local pins for inherited builds and require explicit trust for other sources."""
    pipeline = report.get('pipeline_id', 'default')
    if pipeline != 'default':
        if not re.fullmatch('[1-9][0-9]{0,18}', pipeline):
            raise ValueError('Invalid build pipeline')
        options = client.call(base + '/build_options?pipeline_id=' + pipeline)
        if options.get('independent'):
            if not expected_sha or not re.fullmatch('[a-f0-9]{64}', expected_sha):
                raise Refused('Review the independent source and supply its approved --source-sha')
            if (expected_sha != report['sha'] or len(options['sources']) != 1
                    or options['sources'][0]['sha'] != expected_sha
                    or options['sources'][0]['ref'] != 'git@' + report['commit']
                    or options['templates'][0]['ref'] != 'local-' + report['kind'] + '@1'):
                raise Refused('Independent source or template no longer matches the reviewed build')
            return
    if expected_sha is not None:
        raise Refused('Only an independently bound CI accepts --source-sha')
    pin = json.loads((runner.SOURCES/(project+'.json')).read_text())
    if any(report.get(k) != v for k,v in pin.items()):
        raise ValueError('Project source no longer matches build')


def promote(client, project, release, *, rollback=False, site_handler=None, site_target=None, source_sha=None):
    if runner.CLUSTER:
        raise Refused('The local staging driver cannot deploy a remote installation')
    with (stack.STATE/'promote.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return promote_locked(client, project, release, rollback, site_handler, site_target, source_sha)


def promote_locked(client, project, release, rollback, site_handler, site_target=None, source_sha=None):
    base = '/projects/'+project
    plan = next((x for x in client.entries(base+'/releases') if x['id']==release),None)
    if not plan or plan['status']!='approved' or plan['target']!='staging':
        raise ValueError('A reviewed staging request is required')
    grants = client.call(base)['permissions']
    if 'deployments.report' not in grants:
        raise ValueError('Deployment permission required')
    run_id = plan['run_id']
    location = runner.RUNS / (project+'-'+run_id)
    action = 'rollback' if rollback else 'deploy'
    pending = location / f'pending-{release}-{action}.json'
    journal = location / f'applying-{release}-{action}.json'
    if pending.exists():
        event = json.loads(pending.read_text())['event']
        if event['target'] == 'devops':
            staging_target(project, 'stack', plan, None)
        journal.unlink(missing_ok=True)
        return submit_receipt(client, base, pending)
    if journal.exists():
        staging_target(project, 'stack', plan, None)
        if recover(client, base, journal, pending):
            return submit_receipt(client, base, pending)
    report = runner.fetch_report(project, run_id)
    if report['project_id'] != project or report['run_id'] != run_id:
        raise ValueError('Unexpected project or run')
    destination = staging_target(project, report['kind'], plan, site_target)
    if report['kind'] == 'site' and not site_handler:
        raise Refused('Site releases require a separate target adapter')
    check_environment(client, base, plan, destination, recovery=rollback)
    if not rollback:
        verify_source(client, base, project, report, source_sha)
        if plan.get('check_status') != 'passed':
            raise Refused('The latest artifact check must pass')
        data = client.call(base+'/releases/'+release+'/download')
    else:
        # Rollback uses the original verified evidence. A failing recheck must
        # block new downloads and deployments, never restoration of the prior state.
        data = (location/'artifact.zip').read_bytes()
    digest = 'sha256:'+runner.digest(data)
    if digest != plan['artifact_digest'] or digest != report['artifact_digest']:
        raise ValueError('Approved artifact mismatch')
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        page = z.read('index.html')
    target = 'devops' if report['kind']=='stack' else 'site'
    event = dict(release_id=release, target=target, action=action)
    receipt = dict(key=str(uuid.uuid4()), event=event, actor=client.call('/me')['id'])
    state_path = location / f'prior-{release}.json'
    if rollback and not state_path.exists():
        state_path = location / 'prior.json'
    try:
        if target == 'devops':
            refs = validate_images(report, page, rollback=rollback)
            rollout(client, base, refs, state_path, rollback, journal, receipt)
        else:
            binding_path = location / f'site-{release}.json'
            coordinates = {key: destination.get(key, '') for key in
                           ('project', 'environment_id', 'kind', 'address', 'namespace')}
            if binding_path.exists():
                if json.loads(binding_path.read_text()) != coordinates:
                    raise Refused('Use the original site adapter target')
            elif rollback:
                raise Refused('Original site adapter target is missing')
            else:
                runner.save(binding_path, coordinates)
            info = site_handler(page, state_path, rollback)
    except Refused:
        raise
    except Exception as err:
        if journal.exists():
            if 'restore_error' not in json.loads(journal.read_text()):
                raise Refused('Interrupted deployment. Inspect the saved operation before retrying.') from err
            recover(client, base, journal, pending)
        else:
            event.update(status='failed', detail=type(err).__name__)
            runner.save(pending, receipt)
        submit_receipt(client, base, pending)
        raise
    if target == 'devops':
        save_verified(pending, json.loads(journal.read_text()))
        journal.unlink()
    else:
        event.update(status='succeeded', detail=info)
        runner.save(pending, receipt)
    record = submit_receipt(client, base, pending)
    print('Verified', event, flush=True)
    return record


if __name__ == '__main__':
    runner.prepare()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project',type=int)
    parser.add_argument('release',type=int)
    parser.add_argument('--rollback',action='store_true')
    parser.add_argument('--source-sha', help='Reviewed source archive SHA-256 for an independently bound CI')
    args = parser.parse_args()
    if args.rollback and args.source_sha:
        parser.error('Rollback uses the original verified build')
    token = sys.stdin.readline().strip()
    if not token.startswith('pat_'):
        parser.error('Pass a publisher PAT on stdin')
    promote(Client(token),str(args.project),str(args.release),rollback=args.rollback,source_sha=args.source_sha)
