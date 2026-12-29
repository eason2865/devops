#!/usr/bin/env python3
"""Deliver an approved, single-page staging artifact to one registered VM."""
import argparse
import fcntl
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import uuid
import zipfile

from deliver import Client, GateRejected, Refused, check_environment
from runner import ROOT, MIB, digest, save


def inventory(path):
    """Only read a fixed static schema. Never execute an inventory plugin."""
    if not path.is_file() or path.is_symlink() or path.stat().st_mode & 0o077:
        raise Refused('Use a private operator inventory (chmod 600)')
    obj = json.loads(path.read_text())
    for key in ('all', 'hosts', 'devops_site'):
        if not isinstance(obj, dict) or set(obj) != {key}:
            raise Refused('Expected one static host: all.hosts.devops_site')
        obj = obj[key]
    if not isinstance(obj, dict) or set(obj) != {
            'project_id', 'environment_id', 'ansible_host', 'ansible_user', 'site_root', 'probe_port'}:
        raise Refused('Invalid inventory fields')
    for key in ('project_id', 'environment_id'):
        if not isinstance(obj[key], str) or not re.fullmatch('[1-9][0-9]{0,18}', obj[key]):
            raise Refused('Project and environment IDs must be positive decimal strings')
    if any(not isinstance(obj[k], str) for k in ('site_root', 'ansible_host', 'ansible_user')):
        raise Refused('Expected a document root, host and user')
    root = Path(obj['site_root'])
    if (not root.is_absolute() or len(root.parts) < 3 or
            any(not re.fullmatch('[A-Za-z0-9_-][A-Za-z0-9_.-]*', p) for p in root.parts[1:]) or
            str(root) != obj['site_root'] or
            not re.fullmatch('[A-Za-z0-9][A-Za-z0-9.-]{0,252}', obj['ansible_host']) or
            not re.fullmatch('[a-z_][a-z0-9_-]{0,31}', obj['ansible_user']) or
            obj['ansible_user'] == 'root' or type(obj['probe_port']) is not int or
            not 1 <= obj['probe_port'] <= 65535):
        raise Refused('Invalid document root, VM address, deployment user or probe port')
    return obj


def play(host, page, previous='', desired=''):
    if desired and digest(page.read_bytes()) != desired:
        raise Refused('Saved page changed')
    # Regenerate the inventory in a private directory, with no adjacent
    # host_vars, group_vars, dynamic groups, local connection or escalation.
    with tempfile.TemporaryDirectory() as tmp:
        folder = Path(tmp)
        save(folder/'inventory.json', {'all': {'hosts': {'devops_site': host}}})
        verified = folder/'verified.html'
        save(folder/'vars.json', dict(local_page=str(page), verified_page=str(verified), snapshot=not desired,
                                      previous_digest=previous, desired_digest=desired))
        config = folder/'ansible.cfg'
        config.write_text('[defaults]\nhost_key_checking=True\nretry_files_enabled=False\n'
                          '[ssh_connection]\nssh_args=-o StrictHostKeyChecking=yes -o BatchMode=yes\n')
        env = {k: os.environ[k] for k in ('PATH', 'HOME', 'SSH_AUTH_SOCK', 'LANG', 'LC_ALL')
               if k in os.environ}
        env['ANSIBLE_CONFIG'] = str(config)
        subprocess.run(['ansible-playbook', '-i', 'inventory.json', '--limit', 'devops_site',
                        '--connection', 'ssh', '--extra-vars', '@vars.json',
                        str(ROOT/'deploy/ansible/site.yml')], cwd=folder, env=env, check=True,
                       stdin=subprocess.DEVNULL, timeout=180)
        # Ansible can exit zero when no hosts match. Require the actual bytes.
        if not verified.is_file() or not 0 < verified.stat().st_size <= MIB:
            raise Refused('No verified remote page')
        data = verified.read_bytes()
        if not desired:
            page.write_bytes(data)
        elif digest(data) != desired:
            raise Refused('The installed page did not match its approved digest')


def approved(client, base, release, host, recovery):
    plan = next((p for p in client.entries(base+'/releases') if p['id'] == release), None)
    if not plan or plan['target'] != 'staging' or plan['status'] != 'approved':
        raise Refused('An approved staging request is required')
    check_environment(client, base, plan, dict(kind='vm', address=host['ansible_host'],
                      namespace='', environment_id=host['environment_id']), recovery=recovery)
    if not recovery and plan.get('check_status') != 'passed':
        raise Refused('Latest quality check must pass')
    return plan


def candidate(client, base, plan):
    run = next((r for r in client.entries(base+'/runs?view=artifacts&pipeline_id='+plan['pipeline_id'])
                if r['id'] == plan['run_id']), None)
    if (not run or run['template_ref'] != 'local-site@1' or run['status'] != 'succeeded'
            or run['artifact_digest'] != plan['artifact_digest'] or run['pipeline_id'] != plan['pipeline_id']):
        raise Refused('Expected an approved site build from the selected CI')
    data = client.call(base+'/releases/'+plan['id']+'/download')
    if 'sha256:'+digest(data) != plan['artifact_digest']:
        raise Refused('Approved ZIP digest mismatch')
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        if z.namelist() != ['index.html'] or not 0 < z.getinfo('index.html').file_size <= MIB:
            raise Refused('A single bounded index.html is required')
        return z.read('index.html')


def promote(client, host, release, rollback, folder):
    base = '/projects/'+host['project_id']
    required = {'release.view', 'deployments.report', 'deployments.view'}
    if not required <= set(client.call(base)['permissions']):
        raise Refused('Missing publishing permissions')
    actor = client.call('/me')['id']
    ledger, before, after = folder/'state.json', folder/'before.html', folder/'after.html'
    state = json.loads(ledger.read_text()) if ledger.exists() else {}
    plan = approved(client, base, release, host, recovery=bool(state))
    scope = digest(json.dumps([host, release, actor, plan['artifact_digest'], plan['cd_id'],
                               plan['cd_version'], plan['environment_version']], sort_keys=True).encode())
    if not state:
        if rollback:
            raise Refused('No local receipt to restore')
        if any(record['release_id'] == release for record in client.entries(base+'/deployments')):
            raise Refused('Existing deployment: reconcile with its original operator')
        page = candidate(client, base, plan)
        after.write_bytes(page)
        play(host, before)
        previous = digest(before.read_bytes())
        if previous == digest(page):
            raise Refused('This page is already installed')
        state = dict(scope=scope, key=uuid.uuid4().hex, phase='applying',
                     before=previous, after=digest(page))
        save(ledger, state)
    if state['scope'] != scope:
        raise Refused('Use the original publisher, inventory and release')

    def change(phase):
        state['phase'] = phase
        save(ledger, state)

    def report(action, status, detail):
        event = dict(release_id=release, target='site', action=action, status=status, detail=detail)
        client.call(base+'/deployments', event, expect=201, key=state['key']+'-'+action+'-'+status)

    if rollback:
        if state['phase'] not in ('done', 'restoring', 'rollback_report', 'rolled_back'):
            raise Refused('Reconcile the previous attempt before rollback')
        if state['phase'] == 'done':
            change('restoring')
    if state['phase'] == 'applying':
        try:
            approved(client, base, release, host, recovery=False)
            play(host, after, state['before'], state['after'])
        except (Exception, KeyboardInterrupt) as exc:
            print('Promotion stopped:', type(exc).__name__, file=sys.stderr)
            change('recovering')
        else:
            change('report')
    if state['phase'] == 'report':
        # A lost response must be replayed before deciding to restore.
        try:
            report('deploy', 'succeeded', 'Ansible verified index.html sha256:'+state['after'])
        except GateRejected:
            change('recovering')
        else:
            change('done')
    if state['phase'] in ('recovering', 'restoring'):
        play(host, before, state['after'], state['before'])
        change('failure_report' if state['phase'] == 'recovering' else 'rollback_report')
    if state['phase'] == 'failure_report':
        report('deploy', 'failed', 'VM deployment rejected or failed. Previous page verified.')
        change('failed')
    if state['phase'] == 'rollback_report':
        report('rollback', 'succeeded', 'Ansible restored index.html sha256:'+state['before'])
        change('rolled_back')
    if state['phase'] != ('rolled_back' if rollback else 'done'):
        raise Refused('Deployment failed or was rolled back. Submit a new release request.')
    print('VM', host['project_id'], release, state['phase'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('inventory', type=Path)
    parser.add_argument('release', type=int)
    parser.add_argument('--rollback', action='store_true')
    args = parser.parse_args()
    token = sys.stdin.readline().strip()
    if args.release < 1 or not token.startswith('pat_'):
        parser.error('Provide a positive release ID and publisher PAT on stdin')
    os.umask(0o077)
    host = inventory(args.inventory)
    release = str(args.release)
    root = ROOT/'.local/ansible'
    folder = root/(host['project_id']+'-'+release)
    folder.mkdir(parents=True, exist_ok=True)
    with (root/'promote.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        promote(Client(token), host, release, args.rollback, folder)


if __name__ == '__main__':
    main()
