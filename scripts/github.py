#!/usr/bin/env python3
"""Receive authenticated GitHub pushes on a trusted operator's loopback interface."""
import argparse
import fcntl
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import re
import sqlite3
import subprocess
import threading
import time

import runner
from deliver import Client


def credential(path):
    if not path.is_file() or path.stat().st_mode & 0o077:
        raise ValueError('Credential files must be private (chmod 600)')
    return path.read_text().strip()


def origin(repo):
    # Read only a preconfigured remote. Never use clone_url or a URL from a request.
    url = runner.output('git', 'remote', 'get-url', 'origin', cwd=repo)
    match = re.fullmatch(r'(?:https://github\.com/|git@github\.com:|ssh://git@github\.com/)'
                         r'([a-zA-Z0-9-]+/[a-zA-Z0-9_.-]+?)(?:\.git)?/?', url)
    if not match:
        raise ValueError('Use a trusted GitHub origin with no embedded credentials')
    return match[1].lower()


def matches(config, repo, ref):
    if not config['enabled'] or config['paused'] or config['repository'] != repo:
        return False
    m = re.fullmatch(r'refs/(heads|tags)/([A-Za-z0-9_./-]{1,200})', ref)
    if not m:
        return False
    rules = config['branches' if m[1] == 'heads' else 'tags']
    return any(m[2].startswith(p[:-1]) if p.endswith('*') else m[2] == p for p in rules)


def fetch(repo, project, ref, after):
    # Use a private ref, never switch the working tree, update tracking branches,
    # run repository hooks or recurse into submodules on the operator.
    target = 'refs/devops/github/' + project
    subprocess.run(['git', '-c', 'core.hooksPath=/dev/null', '-c', 'protocol.allow=never',
                    '-c', 'protocol.ssh.allow=always', '-c', 'protocol.https.allow=always',
                    '-c', 'http.followRedirects=false', 'fetch', '--no-tags', '--refmap=',
                    '--no-recurse-submodules', '--no-write-fetch-head', '--no-auto-maintenance',
                    'origin', '+'+ref+':'+target], cwd=repo, check=True, timeout=90,
                   env={**os.environ, 'GIT_TERMINAL_PROMPT': '0'},
                   stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    obj = runner.output('git', 'rev-parse', '--verify', target, cwd=repo)
    commit = runner.output('git', 'rev-parse', '--verify', target+'^{commit}', cwd=repo)
    # An annotated tag may point at a tag object. Never rewind an advanced ref.
    return commit if after in (obj, commit) else None


class Receiver:
    def __init__(self, project, repo, token_path, secret, pipeline_id='default'):
        self.project = project
        self.pipeline_id = pipeline_id
        self.repo = repo
        self.name = origin(repo)
        self.base = '/projects/' + project
        self.token_path = token_path
        self.secret = secret
        self.store = runner.STATE / ('github-'+project+'.sqlite3')
        with sqlite3.connect(self.store) as db:
            db.execute("""CREATE TABLE IF NOT EXISTS queue (
                delivery TEXT PRIMARY KEY, event_sha TEXT NOT NULL UNIQUE,
                repository TEXT NOT NULL, ref TEXT NOT NULL, tip TEXT NOT NULL,
                version TEXT NOT NULL, received REAL NOT NULL, outcome TEXT,
                retry_at REAL NOT NULL DEFAULT 0)""")
            db.execute('CREATE INDEX IF NOT EXISTS pending ON queue(retry_at) WHERE outcome IS NULL')
            if not any(column[1] == 'pipeline_id' for column in db.execute('PRAGMA table_info(queue)')):
                db.execute("ALTER TABLE queue ADD COLUMN pipeline_id TEXT NOT NULL DEFAULT 'default'")

    def accept(self, headers, body):
        signed = 'sha256=' + hmac.digest(self.secret, body, 'sha256').hex()
        if not hmac.compare_digest(signed.encode(), headers.get('X-Hub-Signature-256', '').encode()):
            return 401
        event = headers.get('X-GitHub-Event', '')
        if event != 'push':
            return 204
        delivery = headers.get('X-GitHub-Delivery', '').lower()
        if not re.fullmatch(r'[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}', delivery):
            return 400
        try:
            data = json.loads(body)
            name = data['repository']['full_name'].lower()
            ref, tip = data['ref'], data['after']
            if name != self.name:
                return 403
            if data.get('deleted') or tip == '0'*40:
                return 204
            if not isinstance(ref, str) or not re.fullmatch('[a-f0-9]{40}', tip):
                return 400
        except (KeyError, AttributeError, TypeError, ValueError, RecursionError):
            return 400
        event_sha = hashlib.sha256(body).hexdigest()
        with sqlite3.connect(self.store) as db:
            if db.execute('SELECT 1 FROM queue WHERE delivery=? OR event_sha=?',
                          (delivery, event_sha)).fetchone():
                return 200
            config = Client(credential(self.token_path)).call(self.base+'/git')
            if not matches(config, name, ref):
                return 204
            if subprocess.run(['git', 'check-ref-format', ref], cwd=self.repo, timeout=5).returncode:
                return 400
            if db.execute('SELECT count(*) FROM queue WHERE outcome IS NULL').fetchone()[0] >= 128:
                return 503
            db.execute('''INSERT INTO queue(delivery,event_sha,repository,ref,tip,version,received,pipeline_id)
                          VALUES(?,?,?,?,?,?,?,?)''',
                       (delivery, event_sha, name, ref, tip, config['version'], time.time(), self.pipeline_id))
        return 202

    def process(self, row):
        client = Client(credential(self.token_path))
        push = dict(row)
        tip = push.pop('tip')
        pipeline_id = push.pop('pipeline_id', 'default')
        settings = self.base+'/git?delivery='+push['delivery']+'&event_sha='+push['event_sha']
        config = client.call(settings)
        if config['received_run']:
            return 'run '+config['received_run']
        if (config['version'] != push['version'] or push['repository'] != self.name
                or not matches(config, self.name, push['ref'])):
            return 'skipped: configuration changed or builds paused'
        if origin(self.repo) != self.name:
            raise ValueError('Local origin changed')
        binding = json.loads((runner.SOURCES/(self.project+'.json')).read_text())
        kind = binding['kind']
        if binding['project_id'] != self.project or kind not in ('stack', 'site'):
            raise ValueError('Invalid local binding')
        inherited_by = None
        if pipeline_id != 'default':
            if not any(p['id'] == pipeline_id and p['kind'] in (kind, 'archive')
                       for p in client.call(self.base+'/pipelines')['items']):
                return 'skipped: pipeline archived or unavailable'
            inherited_by = pipeline_id
        options_path = self.base+'/build_options?pipeline_id='+pipeline_id
        options = client.call(options_path)
        if options.get('can_run') is not True:
            return 'skipped: no permission to run this pipeline'
        if options.get('independent') or not options['templates']:
            return 'skipped: independent or unavailable pipeline source'
        template = options['templates'][0]['ref']
        if any(r['status'] in ('pending', 'running') for r in
               client.call(self.base+'/runs?limit=100')['items']):
            return None
        commit = fetch(self.repo, self.project, push['ref'], tip)
        if not commit:
            return 'skipped: ref superseded'
        # Check the live configuration again after potentially slow Git transport.
        config = client.call(settings)
        if config['received_run']:
            return 'run '+config['received_run']
        if config['version'] != push['version'] or config['paused']:
            return 'skipped: configuration changed or builds paused'
        # Do not repin the project's inherited source after a revocation
        # during fetch. Admission checks permissions again on the server.
        current = client.call(options_path)
        if current.get('can_run') is not True:
            return 'skipped: no permission to run this pipeline'
        if current.get('independent') or current['templates'] != options['templates']:
            return 'skipped: pipeline source changed'
        source = runner.pin(self.project, kind, self.repo, commit=commit, reuse=binding, inherited_by=inherited_by)
        push['archive_sha'] = source['sha']
        run = client.call(self.base+'/runs',
                          {'template_ref':template,'source_ref':'git@'+commit,
                           'pipeline_id': pipeline_id, 'github':push},
                          key='github-'+push['delivery'], expect=202)
        return 'run '+run['id']

    def drain(self):
        # One consumer serializes project bindings. Unfinished rows survive a
        # restart; each retry uses the original request key and server receipt.
        with sqlite3.connect(self.store) as db:
            db.row_factory = sqlite3.Row
            while True:
                row = db.execute("""SELECT delivery,event_sha,repository,ref,tip,version,received,pipeline_id
                    FROM queue WHERE outcome IS NULL AND retry_at<=? ORDER BY rowid LIMIT 1""",
                                 (time.time(),)).fetchone()
                if not row:
                    time.sleep(1)
                    continue
                try:
                    push = dict(row)
                    expired = time.time() - push.pop('received') > 86400
                    outcome = 'expired: check the run history' if expired else self.process(push)
                    if not outcome:
                        time.sleep(5)
                        continue
                    db.execute('UPDATE queue SET outcome=? WHERE delivery=?', (outcome, row['delivery']))
                    db.commit()
                    print(row['delivery'], outcome, flush=True)
                except Exception as exc:
                    db.rollback()
                    # A deleted branch or transient fetch error must not prevent
                    # a later push on another branch from making progress.
                    db.execute('UPDATE queue SET retry_at=? WHERE delivery=?',
                               (time.time()+30, row['delivery']))
                    db.commit()
                    print(row['delivery'], type(exc).__name__, 'retrying in 30s', flush=True)


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        if self.path != '/github/'+self.server.receiver.project:
            return self.send_error(404)
        if self.headers.get_content_type() != 'application/json' or self.headers.get('Transfer-Encoding'):
            return self.send_error(415)
        try:
            length = int(self.headers.get('Content-Length', ''))
            if not 0 < length <= 4*runner.MIB:
                return self.send_error(413)
            body = self.rfile.read(length)
            if len(body) != length:
                return self.send_error(400)
        except (ValueError, OSError):
            return self.send_error(400)
        try:
            status = self.server.receiver.accept(self.headers, body)
        except Exception as exc:
            print('Cannot accept delivery:', type(exc).__name__, flush=True)
            status = 503
        self.send_response(status)
        self.send_header('Content-Length', '0')
        self.end_headers()

    def log_message(self, *args):
        pass

    def setup(self):
        self.request.settimeout(8)
        super().setup()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project', type=int)
    parser.add_argument('--repository', required=True, type=Path)
    parser.add_argument('--token-file', required=True, type=Path)
    parser.add_argument('--secret-file', required=True, type=Path)
    parser.add_argument('--port', default=19189, type=int)
    parser.add_argument('--pipeline-id', default='default', help='Active named pipeline ID or default')
    args = parser.parse_args()
    if args.pipeline_id != 'default' and (not re.fullmatch('[1-9][0-9]{0,18}', args.pipeline_id)
                                         or int(args.pipeline_id) > 2**63-1):
        parser.error('Invalid pipeline ID')
    project = str(args.project)
    secret = credential(args.secret_file).encode()
    repo = args.repository.resolve()
    token = args.token_file.resolve()
    pat = credential(token)
    if len(secret) < 32 or not pat.startswith('pat_') or pat.encode() == secret or args.project < 1:
        parser.error('Provide a project ID, a private PAT and a distinct webhook secret (at least 32 bytes)')
    runner.prepare()
    with (runner.STATE / ('github-'+project+'.lock')).open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        with HTTPServer(('127.0.0.1', args.port), Handler) as server:
            server.receiver = Receiver(project, repo, token, secret, args.pipeline_id)
            consumer = threading.Thread(target=server.receiver.drain, daemon=True)
            consumer.start()
            print('Listening on 127.0.0.1', args.port, '/github/'+project, flush=True)
            server.timeout = 2
            while consumer.is_alive():
                server.handle_request()
            raise SystemExit('Webhook consumer exited, check the local delivery database')


if __name__=='__main__':
    main()
