#!/usr/bin/env python3
"""Run the fixed devops-verify Jenkins job on an existing checked DevOps ZIP."""
import argparse
import base64
import fcntl
from http.client import HTTPConnection
import json
import os
import re
import secrets
import time
from urllib.parse import urlsplit

from checked_artifact import checked, credential
from kube import ROOT

JOB = '/job/devops-verify'
PARAMS = 'actions[parameters[name,value]]'


def request(path, payload=None, boundary=None):
    basic = base64.b64encode(('devops-bot:' + credential('jenkins-token')).encode()).decode()
    headers = {'Authorization': 'Basic ' + basic}
    if payload is not None:
        headers['Content-Type'] = 'multipart/form-data; boundary=' + boundary
    port = int(os.environ.get('DEVOPS_JENKINS_PORT', '18480'))
    conn = HTTPConnection('127.0.0.1', port, timeout=15)
    try:
        conn.request('GET' if payload is None else 'POST', path, payload, headers)
        with conn.getresponse() as response:
            if payload is not None and response.status == 201:
                location = urlsplit(response.getheader('Location', '')).path
                match = re.fullmatch(r'/queue/item/([1-9][0-9]*)/?', location)
                if not match:
                    raise ValueError('Unexpected Jenkins queue receipt')
                return int(match[1])
            if payload is not None or response.status != 200:
                raise RuntimeError(f'Jenkins HTTP {response.status}')
            return json.loads(response.read(1 << 20))
    finally:
        conn.close()


def submit(params, data):
    boundary = secrets.token_hex(24)
    body = bytearray()
    for name, value in params.items():
        body.extend((f'--{boundary}\r\nContent-Disposition: form-data; name="{name}"'
                     f'\r\n\r\n{value}\r\n').encode())
    body.extend((f'--{boundary}\r\nContent-Disposition: form-data; name="ARTIFACT"; '
                 'filename="artifact.zip"\r\nContent-Type: application/zip\r\n\r\n').encode())
    body.extend(data)
    body.extend(f'\r\n--{boundary}--\r\n'.encode())
    return request(JOB + '/buildWithParameters', body, boundary)


def matching(entry, params):
    actual = {p['name']: p.get('value') for action in entry.get('actions', [])
              for p in action.get('parameters', []) if p.get('name') in params}
    return actual == params


def reserve(key):
    # Optional short lease for submitters on different operator machines.
    # Jenkins history remains authoritative even after Redis is restarted.
    import redis
    with redis.Redis(host='127.0.0.1', port=int(os.environ.get('DEVOPS_REDIS_PORT', '18379')),
                     username='devops', password=credential('redis-password'), protocol=2,
                     socket_connect_timeout=4, socket_timeout=4) as cache:
        return cache.set('devops:jenkins:' + key, 'submitting', nx=True, ex=300)


def verify(artifact, use_redis=False):
    params = dict(PROJECT_ID=artifact.project, RUN_ID=artifact.run, ARTIFACT_SHA256=artifact.digest)
    deadline = time.monotonic() + 300
    queue_id = None
    while time.monotonic() < deadline:
        # Check the queue before builds so a queued item moving to execution
        # between requests will still be visible in at least one response.
        if queue_id is None:
            queue = request('/queue/api/json?tree=items[id,task[name],' + PARAMS + ']')
            queue_id = next((q['id'] for q in queue['items']
                             if q['task']['name'] == 'devops-verify' and matching(q, params)), None)
        job = request(JOB + '/api/json?tree=buildable,builds[number,queueId,result,building,' + PARAMS + ']{0,50}')
        build = next((b for b in job['builds'] if (queue_id is None or b.get('queueId') == queue_id)
                      and matching(b, params)), None)
        if build:
            if not build['building'] and build['result']:
                print(f"devops-verify #{build['number']} {build['result']}")
                if build['result'] != 'SUCCESS':
                    raise RuntimeError('Jenkins verification failed')
                return build['number']
            queue_id = build['queueId']
        elif queue_id is None:
            if not job['buildable']:
                raise RuntimeError('Jenkins verification job disabled')
            if use_redis and not reserve(artifact.key):
                raise RuntimeError('Another submission is pending. Retry after checking Jenkins.')
            queue_id = submit(params, artifact.data)
            print('Jenkins queue item', queue_id, flush=True)
        time.sleep(2)
    raise TimeoutError('Jenkins verification still pending. Check the queue and retry.')


def verify_once(artifact, use_redis=False):
    folder = ROOT / '.local/tools'
    folder.mkdir(parents=True, exist_ok=True)
    with (folder / 'submit.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        return verify(artifact, use_redis)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('project', type=int)
    parser.add_argument('run', type=int)
    parser.add_argument('--redis', action='store_true', help='Require Redis for a short submission lease')
    args = parser.parse_args()
    os.umask(0o077)
    verify_once(checked(args.project, args.run), args.redis)


if __name__ == '__main__':
    main()
