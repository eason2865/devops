"""Loopback-only Worker companion. No checkout, commands or paths from projects."""
import base64
import hashlib
import io
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path, PurePosixPath
import re
import signal
import subprocess
import tarfile
import tempfile
import time

CONFIG = Path('/run/git')
LIMIT = 32 << 20


class Reject(Exception):
    pass


def environment(project, url):
    entries = json.loads((CONFIG / 'repositories.json').read_bytes())
    matches = [r for r in entries if r['project'] == project and r['url'] == url]
    if len(matches) != 1 or not url.startswith('https://'):
        raise Reject(403)
    rule = matches[0]
    env = dict(PATH=os.defpath, HOME='/nonexistent', GIT_TERMINAL_PROMPT='0',
               GIT_CONFIG_NOSYSTEM='1', GIT_ALLOW_PROTOCOL='https', LC_ALL='C')
    if rule.get('token'):
        pair = rule['username'] + ':' + rule['token']
        env.update(GIT_CONFIG_COUNT='1', GIT_CONFIG_KEY_0='http.extraHeader',
                   GIT_CONFIG_VALUE_0='Authorization: Basic ' + base64.b64encode(pair.encode()).decode())
    if (CONFIG / 'ca.crt').is_file():
        env['GIT_SSL_CAINFO'] = str(CONFIG / 'ca.crt')
    return env


def references(raw):
    # The worker limits UTF-8 bytes. Strip Git's annotation marker before
    # applying that limit, and don't let an unsupported name hide other refs.
    refs = {}
    for line in raw.split(b'\n'):
        sha, _, name = line.partition(b'\t')
        ref = name.removesuffix(b'^{}')
        if (not ref.startswith((b'refs/heads/', b'refs/tags/')) or len(ref) > 240
                or not re.fullmatch(b'[a-f0-9]{40}', sha)):
            continue
        try:
            key = ref.decode()
        except UnicodeDecodeError:
            continue
        if name != ref or key not in refs:
            refs[key] = sha.decode()
    if len(refs) > 2000:
        raise Reject(413)
    data = [{'ref': key, 'commit': val} for key, val in sorted(refs.items())]
    return json.dumps(data, ensure_ascii=False).encode()


def fetch(job, deadline):
    url = job['url']
    env = environment(job['project'], url)
    with tempfile.TemporaryDirectory() as directory:
        def git(*args, cap=1 << 20):
            with subprocess.Popen(['git', '-c', 'http.followRedirects=false', '-c', 'core.hooksPath=/dev/null',
                                   '-c', 'fetch.fsckObjects=true', *args], cwd=directory, env=env,
                                  stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                                  start_new_session=True) as p:
                try:
                    # A subprocess may block while writing a large archive. Bound wall
                    # time independently of pipe activity and terminate its helpers too.
                    signal.setitimer(signal.ITIMER_REAL, max(.001, deadline - time.monotonic()))
                    data = p.stdout.read(cap + 1)
                    if len(data) > cap:
                        raise Reject(413)
                    if p.wait():
                        raise Reject(502)
                    return data
                finally:
                    signal.setitimer(signal.ITIMER_REAL, 0)
                    if p.returncode is None:
                        try:
                            os.killpg(p.pid, signal.SIGKILL)
                        except ProcessLookupError:
                            pass

        if job['operation'] == 'probe':
            raw = git('ls-remote', '--heads', '--tags', '--', url)
            return references(raw), {}
        ref = job['ref']
        if job['operation'] != 'sync' or not ref.startswith(('refs/heads/', 'refs/tags/')):
            raise Reject(400)
        git('check-ref-format', ref)
        git('init', '--bare', '--quiet')
        git('fetch', '--quiet', '--no-tags', '--no-recurse-submodules', '--depth=1', '--', url, ref)
        commit = git('rev-parse', '--verify', 'FETCH_HEAD^{commit}').decode().strip()
        if commit != job['commit']:
            raise Reject(409)
        data = git('archive', '--format=tar', commit, cap=LIMIT)
        return data, {'X-Archive-Sha256': hashlib.sha256(data).hexdigest(), 'X-Git-Commit': commit}


def resolve(job):
    deadline = time.monotonic() + 75
    extras = job.get('extra_sources') or []
    if not extras:
        return fetch(job, deadline)
    if job['operation'] != 'sync' or not isinstance(extras, list) or len(extras) > 8:
        raise Reject(400)
    extras = sorted(extras, key=lambda s: s['alias'])
    urls = {job['url']}
    manifest = []
    for source in extras:
        alias = source['alias']
        if (not re.fullmatch('[a-z][a-z0-9_-]{0,31}', alias) or source['url'] in urls
                or manifest and manifest[-1]['alias'] == alias):
            raise Reject(400)
        urls.add(source['url'])
        manifest.append({'alias': alias, 'commit': source['commit']})

    # Use the same deterministic PAX format as scripts/runner.py. Only keep
    # one input archive at a time, and share a single deadline across all Git calls.
    headers = {'comment': job['commit'], 'devops.sources': json.dumps(manifest, separators=(',', ':'))}
    merged = io.BytesIO()
    with tarfile.open(fileobj=merged, mode='w:', pax_headers=headers) as target:
        for source in [job, *extras]:
            prefix = '' if source is job else '.sources/' + source['alias'] + '/'
            data, _ = fetch(dict(project=job['project'], operation='sync', url=source['url'],
                                 ref=source['ref'], commit=source['commit']), deadline)
            with tarfile.open(fileobj=io.BytesIO(data), mode='r:') as archive:
                for item in archive:
                    if time.monotonic() >= deadline:
                        raise Reject(504)
                    path = PurePosixPath(item.name)
                    if (not path.parts or path.is_absolute() or '..' in path.parts
                            or not (item.isfile() or item.isdir())
                            or not prefix and path.parts[0] == '.sources'):
                        raise Reject(422)
                    if merged.tell() + item.size > LIMIT:
                        raise Reject(413)
                    dest = tarfile.TarInfo(prefix + str(path))
                    dest.type, dest.size, dest.mtime = item.type, item.size, item.mtime
                    dest.mode = 0o755 if item.isdir() or item.mode & 0o111 else 0o644
                    target.addfile(dest, archive.extractfile(item) if item.isfile() else None)
                    if merged.tell() > LIMIT:
                        raise Reject(413)
            del data
    data = merged.getvalue()
    if len(data) > LIMIT:
        raise Reject(413)
    return data, {'X-Archive-Sha256': hashlib.sha256(data).hexdigest(), 'X-Git-Commit': job['commit']}


class Handler(BaseHTTPRequestHandler):
    timeout = 10

    def log_message(self, *args):
        pass

    def do_POST(self):
        try:
            size = int(self.headers.get('Content-Length', 0))
            if self.path != '/git' or not 0 < size <= 32 << 10:
                raise Reject(400)
            data, headers = resolve(json.loads(self.rfile.read(size)))
        except Reject as err:
            self.send_error(err.args[0])
            return
        except (ValueError, OSError, KeyError, TypeError, tarfile.TarError):
            self.send_error(502)
            return
        self.send_response(200)
        for key, value in headers.items():
            self.send_header(key, value)
        self.send_header('Content-Length', str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def timeout(*args):
    raise Reject(504)


if __name__ == '__main__':
    signal.signal(signal.SIGALRM, timeout)
    HTTPServer(('127.0.0.1', 8189), Handler).serve_forever()
