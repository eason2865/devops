#!/usr/bin/env python3
"""Report one registered Kubernetes cluster or Linux VM from a trusted operator host."""
import argparse
import base64
from decimal import Decimal
from getpass import getpass
import hashlib
from http.client import HTTPException
import json
import os
from pathlib import Path
import re
import selectors
import stat
import subprocess
import sys
import tempfile
import time

from deliver import Client


VERSION = r'[A-Za-z0-9_.+-]{1,128}'
ARCH = r'[A-Za-z0-9_.-]{1,32}'
DNS_LABEL = r'[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?'
SYSTEM = r'[A-Za-z0-9][A-Za-z0-9_/.+():,\[\] -]{0,127}'


class ProbeError(Exception):
    """Only fixed error codes may leave the operator host."""


def private_file(path):
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077 or info.st_uid != os.geteuid():
        raise ValueError('Expected a private regular file owned by the operator')


def inventory(path):
    private_file(path)
    data = json.loads(path.read_bytes())
    keys = {'project_id', 'resource_id', 'version', 'kind', 'address'}
    if not isinstance(data, dict) or not keys <= data.keys():
        raise ValueError('Invalid resource inventory')
    for key in ('project_id', 'resource_id', 'version'):
        if not re.fullmatch(r'[1-9][0-9]{0,18}', data[key]):
            raise ValueError('Invalid ID or version')
    if data['kind'] == 'vm':
        keys.update(('user', 'port', 'known_hosts', 'identity_file'))
        if (keys != data.keys() or len(data['address']) > 253
                or not all(re.fullmatch(DNS_LABEL, part, re.ASCII | re.I) for part in data['address'].split('.'))
                or not re.fullmatch(r'[a-z_][a-z0-9_-]{0,31}', data['user']) or data['user'] == 'root'
                or type(data['port']) is not int or not 1 <= data['port'] <= 65535):
            raise ValueError('Expected a host, non-root SSH user and port')
        for key in ('identity_file', 'known_hosts'):
            # SSH config accepts expansion tokens and lists of paths. Permit one literal path.
            if not re.fullmatch(r'/[A-Za-z0-9_./-]+', data[key]):
                raise ValueError('Expected an absolute SSH file path')
            private_file(Path(data[key]))
    elif (data['kind'] != 'kubernetes' or data.keys() != keys
          or not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.:@/-]{0,252}', data['address'])):
        raise ValueError('Expected a kubectl context')
    return data


def command(args, limit=65536):
    """Bound the time and bytes consumed by both output streams. Never log diagnostics."""
    with subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.PIPE, env={**os.environ, 'LC_ALL': 'C'}) as child:
        out, err = bytearray(), bytearray()
        deadline = time.monotonic() + 15
        try:
            with selectors.DefaultSelector() as poll:
                poll.register(child.stdout, selectors.EVENT_READ, (out, limit))
                poll.register(child.stderr, selectors.EVENT_READ, (err, 65536))
                while poll.get_map():
                    events = poll.select(deadline - time.monotonic())
                    if not events or time.monotonic() >= deadline:
                        raise ProbeError('timeout')
                    for key, _ in events:
                        stream, size = key.data
                        chunk = os.read(key.fd, 65536)
                        if not chunk:
                            poll.unregister(key.fileobj)
                        stream.extend(chunk)
                        if len(stream) > size:
                            raise ProbeError('invalid_response')
            if child.wait(timeout=deadline - time.monotonic()) == 0:
                return bytes(out)
        finally:
            if child.poll() is None:
                child.kill()
        message = err.lower()
        if child.returncode == 77 or any(x in message for x in
                (b'permission denied', b'forbidden', b'unauthorized', b'must be logged in')):
            raise ProbeError('permission_denied')
        if any(x in message for x in (b'host key', b'certificate', b'x509:')):
            raise ProbeError('identity_mismatch')
        if any(x in message for x in (b'timeout', b'timed out', b'deadline exceeded')):
            raise ProbeError('timeout')
        raise ProbeError('unreachable')


def quantity(value, cpu=False):
    # Kubernetes reports allocatable quantities (not current utilization).
    match = re.fullmatch(r'([0-9]{1,20}(?:\.[0-9]{1,9})?)([numkMGTPE]|[KMGTPE]i|[eE][+-]?[0-9]{1,2})?', value)
    if not match:
        raise ValueError('Invalid resource quantity')
    number, unit = match.groups()
    amount = Decimal(number)
    if unit and unit.endswith('i'):
        amount *= 1024 ** ('KMGTPE'.index(unit[0]) + 1)
    elif unit and len(unit) > 1:
        amount = amount.scaleb(int(unit[1:]))
    elif unit:
        scale = {'n': -9, 'u': -6, 'm': -3, 'k': 3, 'M': 6, 'G': 9, 'T': 12, 'P': 15, 'E': 18}
        amount = amount.scaleb(scale[unit])
    return int(amount * 1000 if cpu else amount / 1048576)


def system_name(label, fallback):
    if label and re.fullmatch(SYSTEM, label) and label.strip() == label:
        return label
    if not re.fullmatch(SYSTEM, fallback) or fallback.strip() != fallback:
        raise ValueError('Invalid operating system')
    return fallback


def node_info(item):
    status = item['status']
    name = item['metadata']['name']
    info, capacity = status['nodeInfo'], status['allocatable']
    conditions = {}
    for condition in status.get('conditions', []):
        key, value = condition['type'], condition['status']
        if (not isinstance(key, str) or not key or key in conditions
                or value not in ('True', 'False', 'Unknown')):
            raise ValueError('Invalid node conditions')
        conditions[key] = value
    ready = conditions.get('Ready', 'Unknown')
    paused = item.get('spec', {}).get('unschedulable', False)
    cpu = quantity(capacity['cpu'], cpu=True)
    memory = quantity(capacity['memory'])
    if (type(paused) is not bool
            or len(name) > 253 or not all(re.fullmatch(DNS_LABEL, part) for part in name.split('.'))
            or not re.fullmatch(ARCH, info['architecture'])
            or not re.fullmatch(VERSION, info['kubeletVersion']) or cpu > 1048576000 or memory > 1 << 40):
        raise ValueError('Invalid node state')
    pressure = {'MemoryPressure': 'memory', 'DiskPressure': 'disk',
                'PIDPressure': 'pid', 'NetworkUnavailable': 'network'}
    return dict(name=name, ready=ready.lower(), unschedulable=paused,
                pressure=[v for k, v in pressure.items() if conditions.get(k) == 'True'],
                os=system_name(info.get('osImage'), info['operatingSystem']),
                arch=info['architecture'], kubelet=info['kubeletVersion'],
                cpu_millis=cpu, memory_mib=memory)


def kubernetes(config, registered):
    # Resolve the local context only. No credentials are fetched from the service.
    args = ['kubectl', '--context=' + config['address'], '--request-timeout=10s']
    cluster = json.loads(command([*args, 'config', 'view', '--minify', '--flatten', '--raw',
                                  '-o', 'jsonpath={.clusters[0].cluster}']))
    server = cluster['server']
    ca = base64.b64decode(cluster.get('certificate-authority-data', ''), validate=True)
    if (not server.startswith('https://') or cluster.get('insecure-skip-tls-verify') or cluster.get('proxy-url')
            or cluster.get('tls-server-name')):
        raise ProbeError('identity_mismatch')
    if registered.get('api_server') or registered.get('ca_sha256'):
        if (not ca or registered.get('api_server') != server
                or registered.get('ca_sha256') != hashlib.sha256(ca).hexdigest()):
            raise ProbeError('identity_mismatch')
    with tempfile.TemporaryDirectory() as tmp:
        args += ['--server=' + server, '--insecure-skip-tls-verify=false']
        if ca:
            path = Path(tmp) / 'ca.crt'
            path.write_bytes(ca)
            args.append('--certificate-authority=' + str(path))
        version = json.loads(command([*args, 'get', '--raw=/version']))['gitVersion']
        page = json.loads(command([*args, 'get', '--raw=/api/v1/nodes?limit=81'], 32 << 20))
    if not re.fullmatch(VERSION, version) or not isinstance(page['items'], list):
        raise ValueError('Invalid Kubernetes response')
    if page.get('metadata', {}).get('continue') or len(page['items']) > 80:
        raise ProbeError('too_many_nodes')
    nodes = [node_info(row) for row in page['items']]
    if len({n['name'] for n in nodes}) != len(nodes):
        raise ValueError('Duplicate nodes')
    return dict(version=version, nodes=sorted(nodes, key=lambda n: n['name']))


# A fixed, read-only Linux query. Never interpolate arguments into a remote shell.
LINUX_INFO = """set -eu
export LC_ALL=C PATH=/usr/bin:/bin:/usr/sbin:/sbin
test "$(id -u)" -gt 0 || exit 77
uname -s
uname -m
uname -r
awk '/^cpu[0-9]+ / {n++} END {print n}' /proc/stat
awk '/^MemTotal:/ {print $2}' /proc/meminfo
df -Pk / | awk 'NR==2 {print $2, $4}'
if test -r /etc/os-release; then
    awk '/^PRETTY_NAME=/ {sub(/^PRETTY_NAME=/,""); print; exit}' /etc/os-release
fi
"""


def vm(config):
    data = command(['ssh', '-F', '/dev/null', '-nT', '-oBatchMode=yes', '-oConnectTimeout=8',
                    '-oStrictHostKeyChecking=yes', '-oGlobalKnownHostsFile=/dev/null', '-oUpdateHostKeys=no',
                    '-oUserKnownHostsFile=' + config['known_hosts'], '-oClearAllForwardings=yes',
                    '-oForwardAgent=no', '-oIdentityAgent=none', '-oIdentitiesOnly=yes',
                    '-i', config['identity_file'], '-p', str(config['port']), '-l', config['user'],
                    '--', config['address'], LINUX_INFO])
    system, arch, kernel, cpus, memory, disk, *labels = data.decode('utf-8', 'replace').splitlines()
    total, free = map(int, disk.split())
    cpus, memory = int(cpus), int(memory) // 1024
    if (system != 'Linux' or len(labels) > 1 or not re.fullmatch(ARCH, arch) or not re.fullmatch(VERSION, kernel)
            or not 1 <= cpus <= 1048576 or not 1 <= memory <= 1 << 40
            or not 0 <= free <= total or not 1 <= total // 1024 <= 1 << 40):
        raise ValueError('Invalid host information')
    os_name = system_name(labels[0].strip('"') if labels else '', system)
    return dict(port=config['port'], os=os_name, arch=arch, kernel=kernel, cpus=cpus,
                memory_mib=memory, disk_total_mib=total // 1024, disk_free_mib=free // 1024)


def probe(client, config):
    url = '/projects/' + config['project_id'] + '/resources/' + config['resource_id'] + '/probe'
    registered = client.call(url)
    if (registered['enabled'] is not True or config['resource_id'] != registered['id']
            or any(config[key] != registered[key] for key in ('project_id', 'kind', 'address', 'version'))):
        raise ValueError('Resource disabled or changed')
    report = dict(version=config['version'], observed_at=registered['server_time'])
    try:
        if config['kind'] == 'kubernetes':
            report['kubernetes'] = kubernetes(config, registered)
            if len(json.dumps(report)) > 65536:
                del report['kubernetes']
                raise ProbeError('too_many_nodes')
        else:
            report['vm'] = vm(config)
    except ProbeError as exc:
        report['error'] = str(exc)
    except (TimeoutError, subprocess.TimeoutExpired):
        report['error'] = 'timeout'
    except OSError:
        report['error'] = 'tool_unavailable'
    except (ValueError, KeyError, TypeError, AttributeError, RecursionError):
        report['error'] = 'invalid_response'
    client.call(url, report, expect=201)
    return report.get('error')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('inventory', type=Path, help='Private operator JSON, not a repository file')
    args = parser.parse_args()
    try:
        token = (getpass('Operator PAT: ') if sys.stdin.isatty() else sys.stdin.readline()).strip()
    except EOFError:
        parser.error('Expected an operator PAT')
    if not token.startswith('pat_'):
        parser.error('Provide a PAT via standard input')
    try:
        target = inventory(args.inventory)
    except (OSError, ValueError, TypeError, AttributeError, RecursionError):
        parser.error('Check the inventory fields, file ownership and permissions')
    try:
        error = probe(Client(token), target)
    except (OSError, HTTPException, RuntimeError, ValueError, KeyError, TypeError):
        parser.error('Check access rules, project permissions, target identity, resource version and connectivity')
    if error:
        sys.exit('Reported probe failure: ' + error)
    print('Reported', target['kind'], 'resource', target['resource_id'])


if __name__ == '__main__':
    main()
