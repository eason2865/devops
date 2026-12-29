"""Acceptance on the dedicated devops Compose project. Stops its worker temporarily."""
from pathlib import Path
from http.cookiejar import CookieJar
from urllib.request import build_opener, HTTPCookieProcessor, Request
from urllib.error import HTTPError
import hashlib
import json
import os
import subprocess
import threading
import time
import uuid
import zipfile

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
BASE = 'http://127.0.0.1:18180'
TARGET = 'http://127.0.0.1:18181/'
STACK = 'scripts/stack.sh'


def call(client, path, data=None, expected=200, key=None):
    req = Request(BASE + path, None if data is None else json.dumps(data).encode(),
                  {'X-Requested-With': 'fetch', 'Content-Type': 'application/json',
                   'Idempotency-Key': key or str(uuid.uuid4())})
    try:
        response = client.open(req, timeout=10)
    except HTTPError as exc:
        response = exc
    with response:
        body = response.read()
        if response.status != expected:
            raise RuntimeError(f'{path}: {response.status}, expected {expected}, request={response.headers.get("X-Request-ID")}')
        if body and expected < 400:
            if response.headers.get_content_type() == 'application/zip':
                return body
            return json.loads(body)['data']


def login(name):
    client = build_opener(HTTPCookieProcessor(CookieJar()))
    token = (ROOT / '.local/secrets' / name).read_text().strip()
    call(client, '/api/auth/login', {'token': token}, 204)
    return client


def site():
    with build_opener().open(TARGET, timeout=5) as response:
        return response.read()


def main():
    call(build_opener(), '/api/dev/accounts', expected=404)
    call(build_opener(), '/api/me', expected=401)
    admin, owner, dev = map(login, ['admin', 'maintainer', 'developer'])
    slug = 'accept-' + uuid.uuid4().hex[:8]
    project = call(admin, '/api/projects', {'slug': slug, 'name': '部署验证 ' + slug[-4:],
                                             'maintainer_id': '2'}, 201)
    base = '/api/projects/' + project['id']
    call(admin, base, expected=404)
    call(owner, base + '/members', {'principal_id': '3', 'roles': ['developer']}, 201)
    options = call(dev, base + '/build_options')
    payload = {'template_ref': options['templates'][0]['ref'], 'source_ref': options['sources'][0]['ref']}
    key = str(uuid.uuid4())
    try:
        subprocess.run([STACK, 'compose', 'stop', 'worker'], check=True)
        first = call(dev, base + '/runs', payload, 202, key)
        replay = call(dev, base + '/runs', payload, 202, key)
        assert first['id'] == replay['id'] and first['status'] == 'pending'
        assert len(call(dev, base + '/runs')['items']) == 1
    finally:
        subprocess.run([STACK, 'compose', 'start', 'worker'], check=True)
    for _ in range(40):
        run = call(dev, base + '/runs')['items'][0]
        if run['status'] == 'succeeded':
            break
        time.sleep(0.5)
    else:
        raise RuntimeError('worker did not complete the pending run')
    path = base + '/artifacts/' + first['id'] + '/download'
    call(owner, path, expected=404)
    data = call(dev, path)
    digest = 'sha256:' + hashlib.sha256(data).hexdigest()
    assert digest == run['artifact_digest']
    archive = Path('.local') / (slug + '.zip')
    archive.write_bytes(data)
    with zipfile.ZipFile(archive) as z:
        expected = z.read('index.html')
    previous = site()
    if previous == expected:
        raise RuntimeError('verification requires a different baseline page')
    invalid = subprocess.run(['scripts/site.sh', str(archive), 'sha256:' + '0'*64], capture_output=True)
    assert invalid.returncode != 0 and b'digest mismatch' in invalid.stderr
    assert site() == previous
    done = threading.Event()
    pages = []
    failures = []
    def monitor():
        while not done.is_set():
            try:
                page = site()
                if page not in (previous, expected):
                    failures.append("partial response")
                pages.append(page)
            except Exception as exc:
                failures.append(str(exc))
            done.wait(0.005)
    reader = threading.Thread(target=monitor)
    reader.start()
    try:
        for action, result in [([str(archive), digest], expected), (['rollback'], previous), ([str(archive), digest], expected)]:
            subprocess.run(['scripts/site.sh', *action], check=True)
            assert site() == result
    finally:
        done.set()
        reader.join()
    assert not failures and previous in pages and expected in pages, failures
    print('continuous responses', len(pages), 'errors', len(failures))
    call(dev, '/api/auth/logout', {}, 204)
    call(dev, '/api/me', expected=401)
    print('PASS', slug, 'run', first['id'], digest)


if __name__ == '__main__':
    main()
