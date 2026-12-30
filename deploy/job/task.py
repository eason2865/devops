#!/usr/bin/env python3
"""Two containers per build. Only the relay sees this attempt's callback credential."""
import base64
from collections import Counter
from concurrent.futures import CancelledError, ThreadPoolExecutor
from contextlib import contextmanager, nullcontext
import errno
import hashlib
import html
from http.client import HTTPConnection, HTTPException, IncompleteRead
from http.server import BaseHTTPRequestHandler, HTTPServer
import io
import json
import os
from pathlib import Path
import selectors
import shutil
import secrets
import socket
import stat
import subprocess
import sys
import tarfile
import tempfile
from threading import Event, Lock
import time
import zipfile

from coverage_report import parse_coverage
from pipeline import (ATOMS, SCRIPTS, GoTestEvents, InvalidPipeline, archive_commands, atom_commands,
                      isolated_command, load_plan, parse_junit, run_group, stop_process,
                      validate_atom_sources, validate_tasks)

MIB = 1 << 20
PORT = 9091
LIMITS = {'source': 0, 'progress': 512*1024, 'log': MIB, 'tail': 18*1024,
          'bundle': 96*MIB, 'finish': 3*MIB}


def worker_connection():
    # Only retry the handshake. Even a missing response can mean a committed write.
    for attempt in range(3):
        conn = HTTPConnection('worker', 8081, timeout=2)
        try:
            conn.connect()
            conn.sock.settimeout(30)
            return conn
        except OSError as exc:
            conn.close()
            transient = (isinstance(exc, (ConnectionError, TimeoutError)) or
                         isinstance(exc, socket.gaierror) and exc.errno == socket.EAI_AGAIN or
                         exc.errno in (errno.ENETUNREACH, errno.EHOSTUNREACH))
            if attempt == 2 or not transient:
                raise
            time.sleep(.5 * (attempt + 1))


def relay():
    job = json.loads(os.environ['ASSIGNMENT'])
    path = '/jobs/{project_id}/{run_id}/{attempt}/'.format(**job)
    auth = 'Bearer ' + os.environ.pop('CALLBACK_TOKEN')

    class Relay(BaseHTTPRequestHandler):
        def do_POST(self):
            op = self.path.removeprefix('/')
            try:
                n = int(self.headers['Content-Length'])
            except (ValueError, TypeError):
                n = -1
            if op not in LIMITS or not 0 <= n <= LIMITS[op]:
                self.send_error(400)
                return
            # Propagate only a known verb, bounded body and this job's identity.
            # The child cannot choose the upstream, task ID, headers or token.
            try:
                conn = worker_connection()
            except OSError:
                self.send_error(500, 'Worker connection failed')
                return
            try:
                conn.putrequest('POST', path + op)
                conn.putheader('Authorization', auth)
                conn.putheader('Content-Length', str(n))
                conn.endheaders()
                while n:
                    block = self.rfile.read(min(n, 65536))
                    if not block:
                        return
                    conn.send(block)
                    n -= len(block)
                with conn.getresponse() as res:
                    self.send_response(res.status)
                    # Preserve the expected size so a truncated download raises IncompleteRead.
                    if op == 'source' and res.status == 200 and res.length is not None:
                        self.send_header('Content-Length', str(res.length))
                    self.end_headers()
                    if res.status == 200:
                        while block := res.read(65536):
                            self.wfile.write(block)
                        if op == 'finish':
                            self.server.finished = True
            finally:
                conn.close()

    with HTTPServer(('127.0.0.1', PORT), Relay) as server:
        server.finished = False
        while not server.finished:
            server.handle_request()


def encode(data):
    return json.dumps(data, ensure_ascii=False, separators=(',', ':')).encode()


def callback(op, data=b''):
    if isinstance(data, dict):
        data = encode(data)
    conn = HTTPConnection('127.0.0.1', PORT, timeout=40)
    try:
        for attempt in range(100):
            try:
                conn.connect()
                break
            except ConnectionRefusedError:
                if attempt == 99:
                    raise
                time.sleep(.2)
        conn.request('POST', '/' + op, data)
        with conn.getresponse() as res:
            if op == 'source' and res.status in (502, 503, 504):
                raise ConnectionError(f'Source temporarily unavailable ({res.status})')
            if res.status != 200:
                raise RuntimeError(f'{op} was not accepted ({res.status})')
            return res.read()
    finally:
        conn.close()


def fetch_source():
    # Source is the only read-only callback. Discard partial bytes on each retry.
    for attempt in range(3):
        try:
            return callback('source')
        except (ConnectionError, TimeoutError, IncompleteRead):
            if attempt == 2:
                raise
            time.sleep(.25 * (attempt + 1))


def sha(data):
    return hashlib.sha256(data).hexdigest()


def unpack(data, dest, *, source_alias=None):
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:') as source:
        for item in source:
            path = Path(item.name)
            if path.is_absolute() or '..' in path.parts:
                raise ValueError('Source path outside workspace')
            # Existing template tasks use the complete tree. Portable tasks get
            # exactly one checkout, even for recursive discovery by node --test.
            if source_alias:
                if path.parts[:2] != ('.sources', source_alias):
                    continue
                path = path.relative_to(Path('.sources') / source_alias)
            elif source_alias == '' and path.parts[:1] == ('.sources',):
                continue
            target = dest / path
            if not target.resolve().is_relative_to(dest.resolve()):
                raise ValueError('Source path outside workspace')
            if item.isdir():
                target.mkdir(parents=True, exist_ok=True)
            elif item.isfile():
                target.parent.mkdir(parents=True, exist_ok=True)
                with target.open('xb') as f:
                    f.write(source.extractfile(item).read())
                target.chmod(0o755 if item.mode & 0o111 else 0o644)
            else:
                raise ValueError('Unexpected Git entry')


def bundle(binary, dist):
    # Only a Linux binary and static assets. Image assembly happens at promotion
    # using operator-owned recipes, never a Dockerfile from the source archive.
    # rglob traverses a symlink supplied as its root. Check the full
    # frontend output path before enumerating its children.
    if any(path.is_symlink() for path in (dist.parent.parent, dist.parent, dist)):
        raise ValueError('Invalid frontend output directory')
    files = [(binary, 'devops')]
    for f in sorted(dist.rglob('*')):
        info = f.lstat()
        if stat.S_ISDIR(info.st_mode):
            continue
        if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1:
            raise ValueError('Invalid frontend entry')
        files.append((f, 'dist/' + f.relative_to(dist).as_posix()))
    if (not (dist/'index.html').is_file() or not binary.is_file()
            or binary.is_symlink() or binary.stat().st_nlink != 1):
        raise ValueError('Incomplete build outputs')
    if len(files) > 4096 or sum(f.stat().st_size for f, _ in files) > 128*MIB:
        raise ValueError('Oversized build outputs')
    output = io.BytesIO()
    with tarfile.open(fileobj=output, mode='w:gz', dereference=False) as archive:
        for f, name in files:
            archive.add(f, arcname=name, recursive=False)
    data = output.getvalue()
    if len(data) > LIMITS['bundle']:
        raise ValueError('Oversized compressed bundle')
    callback('bundle', data)
    return 'sha256:' + sha(data)


def package(page, filename='index.html'):
    if not 0 < len(page) <= MIB:
        raise ValueError('Artifact empty or oversized')
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, 'w') as z:
        z.writestr(zipfile.ZipInfo(filename), page, compress_type=zipfile.ZIP_DEFLATED)
    return buf.getvalue()


class Stage:
    """One bounded log and at most one active command per built-in stage."""
    def __init__(self, name, commands, repo, options=None, workspace=None, *, test_reports=False):
        self.workspace = workspace
        self.name = name
        self.commands = iter(commands)
        self.repo = repo
        self.parameters = (options or {}).get('parameters', {})
        self.inputs = (options or {}).get('inputs', [])
        self.timeout = (options or {}).get('timeout_seconds')
        self.kind = name.partition('.')[0]
        self.min_coverage = (options or {}).get('min_coverage')
        self.coverage_report = None
        self.coverage_file = None
        if self.min_coverage is not None:
            self.coverage_file = (workspace or repo.parent) / 'coverage.out'
        self.node_test = self.kind in ('unit', 'nodetest')
        self.script = self.kind in SCRIPTS or self.kind in ('build', 'test')
        self.test_report = None
        self.go_tests = GoTestEvents() if test_reports and self.kind == 'gotest' else None
        self.auto_junit = test_reports and self.node_test
        self.junit = None
        if self.auto_junit or test_reports and self.script:
            # Always outside of the checkout, in this instance's fresh directory.
            self.junit = (workspace or repo.parent) / 'junit.xml'
        self.child = None
        self.header = ('\n=== ' + name + ' ===\n').encode()
        self.output = bytearray()
        self.checks = bytearray()
        self.changed = False
        self.final_sent = False
        self.pending_tail = None
        self.start = time.monotonic()
        self.refresh = self.start + 3

    @staticmethod
    def send_tail(data):
        try:
            callback('tail', data)
        except (OSError, HTTPException, RuntimeError):
            # Only the final log upload is mandatory.
            pass

    def upload(self, final=False, reporter=None):
        if self.final_sent:
            return
        if not final and self.pending_tail is not None and not self.pending_tail.done():
            return
        limit = (128 if final else 17) * 1024
        data = self.header + self.output[len(self.checks)-limit:] + self.checks
        if final:
            # A dropped acknowledgement must not cause a second final upload.
            self.final_sent = True
            callback('log', data)
        else:
            if reporter is None:
                self.send_tail(data)
            else:
                # Keep at most one outstanding immutable snapshot per task.
                self.pending_tail = reporter.submit(self.send_tail, data)
            self.refresh = time.monotonic() + 3
            self.changed = False

    def report_success(self):
        self.upload(final=True)
        progress(self.name, 'succeeded', self.test_report, self.coverage_report)

    def collect_coverage(self):
        try:
            data = read_regular(self.coverage_file, 4 * MIB)
        except OSError:
            raise InvalidPipeline('Expected a nonempty regular coverage report up to 4 MiB') from None
        report = parse_coverage(data, node=self.node_test)
        if (self.kind == 'gotest' and report['format'] != 'go' or
                self.node_test and report['format'] != 'lcov'):
            raise InvalidPipeline('Unexpected automatic coverage format')
        self.coverage_report = report
        covered, total = report['covered'], report['total']
        unit = 'statements' if report['format'] == 'go' else 'lines'
        passed = 100 * covered >= total * self.min_coverage
        self.output.extend(f'\nCoverage ({report["format"]}): {covered}/{total} {unit}, '
                           f'minimum {self.min_coverage}%.\n'.encode())
        if not passed:
            raise InvalidPipeline('Coverage below the configured minimum')

    def collect_reports(self, exit_code):
        # A bad report cannot discard a valid sibling result for this task.
        errors = []
        if self.coverage_file:
            try:
                self.collect_coverage()
            except InvalidPipeline as exc:
                errors.append(f'Coverage: {exc}')
        try:
            self.collect_tests(exit_code)
        except InvalidPipeline as exc:
            errors.append(str(exc))
        if errors:
            raise InvalidPipeline('\n'.join(errors))

    def read_junit(self):
        try:
            xml = read_regular(self.junit, MIB)
        except FileNotFoundError:
            if not self.auto_junit:
                return None
            raise InvalidPipeline('Node did not write JUnit output') from None
        except OSError:
            raise InvalidPipeline('Expected a regular, nonempty JUnit file up to 1 MiB') from None
        return parse_junit(xml, node=self.auto_junit)

    def collect_tests(self, exit_code):
        if not self.junit and not self.go_tests:
            return
        label = 'Go test' if self.go_tests else 'JUnit'
        try:
            report = self.go_tests.report() if self.go_tests else self.read_junit()
            if report is None:
                return
            payload = progress_data(self.name, 'succeeded', report, self.coverage_report)
            if len(encode(payload)) > LIMITS['progress']:
                raise InvalidPipeline('Test results exceed the 512 KiB progress limit')
        except InvalidPipeline as exc:
            # Automatic instrumentation must not break previously valid suites.
            # A script that explicitly publishes a report opts into strict checks.
            if not self.auto_junit and not self.go_tests:
                raise InvalidPipeline(f'Invalid JUnit report: {exc}') from None
            self.output.extend(f'\n{label} report skipped: {exc}\n'.encode())
            return
        self.test_report = report
        if any(case['status'] in ('error', 'failed') for case in report['cases']):
            message = f'{label} reported failed or errored test cases'
            if not exit_code:
                raise InvalidPipeline(message)
            self.output.extend(f'\n{message}\n'.encode())

    def record(self, name, state):
        # Never forward repository check stdout, stderr or environment.
        self.checks.extend(f'\n[check] {name}: {state}'.encode())

    def checks_before(self, groups, source, deadline, check_canceled):
        for index, group in enumerate(groups):
            check_canceled()
            self.record('group', 'starting ' + ', '.join(step.name for step in group))
            if index == 0 or time.monotonic() >= self.refresh:
                self.upload()
            run_group(group, source, unpack, deadline, self.record, check_canceled=check_canceled)
        if self.checks:
            self.checks.extend(b'\n')
            self.upload()

    def launch(self, stream, env):
        cmd = next(self.commands, None)
        if cmd is None:
            return False
        if self.node_test and (self.junit or self.coverage_file):
            cmd = [*cmd, '--test-reporter=spec', '--test-reporter-destination=stdout']
            if self.auto_junit:
                cmd.extend(['--test-reporter=junit', f'--test-reporter-destination={self.junit}'])
            if self.coverage_file:
                cmd.extend(['--experimental-test-coverage', '--test-reporter=lcov',
                            f'--test-reporter-destination={self.coverage_file}'])
        if self.coverage_file and self.kind == 'gotest':
            cmd = [*cmd[:2], f'-coverprofile={self.coverage_file}', *cmd[2:]]
        if self.go_tests:
            cmd = [*cmd[:2], '-json', *cmd[2:]]
        if self.workspace is not None:
            # Repository tasks run with only the reviewed snapshot and declared
            # task arguments. Deny access to sibling outputs and the relay.
            if not self.repo.is_dir():
                self.output.extend(b'Test directory not found in the selected repository.\n')
                raise InvalidPipeline('Missing test directory')
            workspace = str(self.workspace)
            env = {'PATH': '/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin', 'CI': 'true',
                   'HOME': workspace, 'TMPDIR': workspace, 'GOPROXY': 'off',
                   'GOTOOLCHAIN': 'local', 'CGO_ENABLED': '0',
                   'DEVOPS_ARTIFACT': str(self.workspace / 'artifact.bin')}
            if self.inputs:
                env['DEVOPS_INPUT_DIR'] = str(self.workspace / 'inputs')
            if self.junit and not self.auto_junit:
                env['DEVOPS_JUNIT'] = str(self.junit)
            if self.coverage_file and self.script:
                env['DEVOPS_COVERAGE'] = str(self.coverage_file)
            cmd = isolated_command(self.workspace, cmd)
        try:
            self.child = subprocess.Popen(cmd, cwd=self.repo, env={**env, **self.parameters},
                                          start_new_session=True,
                                          stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                          stderr=subprocess.STDOUT)
        except (OSError, subprocess.SubprocessError):
            if self.workspace is not None:
                self.output.extend(b'Cannot launch script. Check the Job toolchain and Landlock ABI 4.\n')
            raise
        stream.register(self.child.stdout, selectors.EVENT_READ, self)
        return True

    def drain(self, stream):
        block = os.read(self.child.stdout.fileno(), 65536)
        output = self.go_tests.feed(block) if self.go_tests else block
        if output:
            self.output.extend(output)
            del self.output[:-128*1024]
            self.changed = True
        if not block:
            stream.unregister(self.child.stdout)
            self.child.stdout.close()

    def stop(self):
        if self.child is not None:
            stop_process(self.child)
            self.child.stdout.close()
            self.child = None


def progress_data(stage, status, test_report=None, coverage_report=None):
    data = {'stage': stage, 'status': status}
    if status in ('succeeded', 'failed'):
        if test_report:
            data['test_report'] = test_report
        if coverage_report:
            data['coverage_report'] = coverage_report
    return data


def progress(stage, status, test_report=None, coverage_report=None):
    callback('progress', progress_data(stage, status, test_report, coverage_report))


def run_task(stage, env, deadline, checks, source, reporter, check_canceled):
    stage.start = time.monotonic()
    stage.refresh = stage.start + 3
    if stage.timeout:
        deadline = min(deadline, stage.start + stage.timeout)

    def remaining():
        check_canceled()
        seconds = deadline - time.monotonic()
        if seconds <= 0:
            raise subprocess.TimeoutExpired(stage.name, stage.timeout or 1080)
        return seconds

    try:
        remaining()
        stage.checks_before(checks, source, deadline, check_canceled)
        with selectors.DefaultSelector() as stream:
            while True:
                remaining()
                if not stage.launch(stream, env):
                    break
                while not stage.child.stdout.closed or stage.child.poll() is None:
                    if stream.select(min(.05, remaining())):
                        stage.drain(stream)
                    if stage.changed and time.monotonic() >= stage.refresh:
                        stage.upload(reporter=reporter)
                exit_code, args = stage.child.returncode, stage.child.args
                stage.stop()
                stage.collect_reports(exit_code)
                if exit_code:
                    if stage.name.partition('.')[0] == 'files':
                        stage.output.extend(b'Expected a nonempty file in the selected repository.\n')
                    raise subprocess.CalledProcessError(exit_code, args)
    except subprocess.TimeoutExpired:
        if stage.timeout:
            stage.output.extend(b'\nTask execution timed out.\n')
        raise
    finally:
        stage.stop()
    return round(time.monotonic() - stage.start, 3)


def run_batch(batch, env, deadline, plan, source, elapsed, *, setup=nullcontext, outputs=None):
    """Advance each branch on its own acknowledgements, with one barrier per phase."""
    stopped = Event()

    def check_canceled():
        if stopped.is_set():
            raise CancelledError()

    def start(name):
        check_canceled()
        progress(name, 'running')

    def run_branch(branch):
        stage = None
        try:
            for item in branch:
                name = item.name if isinstance(item, Stage) else item
                reporter.submit(start, name).result()
                # A workspace failure after 'running' still needs a terminal log and status.
                stage = Stage(name, (), None)
                with setup(item) as stage:
                    try:
                        if outputs:
                            outputs.materialize(stage)
                        duration = run_task(stage, env, deadline, plan.get(name, ()), source,
                                            reporter, check_canceled)
                        if outputs:
                            outputs.capture(stage)
                    except Exception:
                        # Signal peers before cleaning up a potentially large workspace.
                        stopped.set()
                        raise
                check_canceled()
                reporter.submit(stage.report_success).result()
                elapsed[name] = duration
                stage = None
        except Exception as exc:
            stopped.set()
            return stage, exc

    # At most three branch threads drain their own output and monitor deadlines.
    # Slow relay writes never block a sibling's stdout or timeout checks.
    with ThreadPoolExecutor(max_workers=1) as reporter, ThreadPoolExecutor(max_workers=len(batch)) as pool:
        futures = [pool.submit(run_branch, [item] if isinstance(item, Stage) else item)
                   for item in batch]
        failures = [result for f in futures if (result := f.result())]
    if failures:
        # All processes have stopped and final successes were acknowledged. A
        # failed task must be reported before any of its siblings can be canceled.
        failures.sort(key=lambda pair: isinstance(pair[1], CancelledError))
        for stage, exc in failures:
            if stage is not None:
                status = 'canceled' if isinstance(exc, CancelledError) else 'failed'
                if isinstance(exc, InvalidPipeline):
                    stage.output.extend(f'\n{exc}\n'.encode())
                stage.output.extend(f'\n[{stage.name}] {status}\n'.encode())
                stage.upload(final=True)
                progress(stage.name, status, stage.test_report, stage.coverage_report)
        raise failures[0][1]


def prepare(job, work):
    if job['kind'] == 'stack':
        for name in ('go', 'pnpm', '.cache'):
            shutil.copytree(Path('/opt/cache')/name, Path('/work')/name)
    source = fetch_source()
    if sha(source) != job['sha']:
        raise ValueError('Unexpected source digest')
    repo = (work / 'product' if job['kind'] == 'archive' else work) / 'repo'
    repo.mkdir(parents=True)
    unpack(source, repo)
    return repo, source, load_plan(repo, job['stages'])


def commands(kind, repo, binary):
    return {
        'verify': [['make', 'verify']],
        'contract': [['make', 'contract']],
        'guards': [['make', 'guards']],
        'backend': [['go', '-C', 'backend', 'build', '-trimpath', '-buildvcs=false',
                     '-o', str(binary), './cmd/devops']],
        'frontend': [['pnpm', '--dir', 'frontend', 'install', '--frozen-lockfile'],
                     ['pnpm', '--dir', 'frontend', 'build']],
        'unit': [['node', '--test']],
        'bundle': [['node', 'build.mjs']],
        'browser': [['node', 'smoke.cjs', (repo / 'dist/index.html').as_uri()]],
    }[kind]


def site_page(repo):
    page = repo / 'dist/index.html'
    if (page.parent.is_symlink() or page.is_symlink() or not page.is_file()
            or not 0 < page.stat().st_size <= MIB):
        raise ValueError('Expected a single regular site page up to 1 MiB')
    return page.read_bytes()


def read_regular(path, limit):
    # Never follow links or wait on a pipe. Read a bounded regular file through
    # the same descriptor that was inspected, including if scripts forked.
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), 'rb') as f:
        info = os.fstat(f.fileno())
        if stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and 0 < info.st_size <= limit:
            data = f.read(limit + 1)
            after = os.fstat(f.fileno())
            if (len(data) == info.st_size == after.st_size and after.st_nlink == 1
                    and info.st_ctime_ns == after.st_ctime_ns):
                return data
    raise OSError('Expected a bounded regular file')


def archive_file(path, limit=MIB):
    try:
        return read_regular(path, limit)
    except OSError:
        pass
    role = 'Primary task' if limit == MIB else 'Producer'
    raise InvalidPipeline(f'{role} must write a regular, nonempty DEVOPS_ARTIFACT up to {limit // MIB} MiB')


class TaskOutputs:
    """Keep immutable snapshots in this attempt only, outside all task workspaces."""

    def __init__(self, options, primary):
        self.readers = Counter(ref for opt in options.values() for ref in opt.get('inputs', []))
        self.primary = primary
        self.snapshots = {}
        self.lock = Lock()

    def capture(self, stage):
        if stage.name not in self.readers:
            return
        # Capture before reporting success and removing this workspace. The
        # Archive CI primary must also fit its final downloadable ZIP entry.
        limit = MIB if stage.name == self.primary else 8 * MIB
        data = archive_file(stage.workspace / 'artifact.bin', limit)
        with self.lock:
            self.snapshots[stage.name] = data

    def materialize(self, stage):
        if not stage.inputs:
            return
        directory = stage.workspace / 'inputs'
        try:
            directory.mkdir()
            for ref in stage.inputs:
                # Parallel consumers each receive their own writable copy.
                # Release memory on the last read, except for final packaging.
                with self.lock:
                    data = self.snapshots[ref]
                    self.readers[ref] -= 1
                    if not self.readers[ref] and ref != self.primary:
                        del self.snapshots[ref]
                with (directory / ref).open('xb') as stream:
                    stream.write(data)
        except (KeyError, OSError) as exc:
            raise InvalidPipeline('Cannot copy upstream output into DEVOPS_INPUT_DIR') from exc


def execute(job, work):
    test_reports = job.get('test_reports') is True
    phases = 'groups' in job  # An older Worker only supports serial stage events.
    deadline = time.monotonic() + 1080
    if phases:
        progress('prepare', 'running')
    try:
        # Old executors must reject unsupported schedules or inputs rather
        # than silently skipping them. Reports always use the template kind.
        with_coverage = str(job.get('kind')).endswith('+coverage')
        if with_coverage:
            job = {**job, 'kind': job['kind'].removesuffix('+coverage')}
        with_inputs = str(job.get('kind')).endswith('+inputs')
        if with_inputs:
            job = {**job, 'kind': job['kind'].removesuffix('+inputs')}
        if str(job.get('kind')).endswith('+branches'):
            if 'branches' not in job or not phases:
                raise InvalidPipeline('Missing branch plan')
            job = {**job, 'kind': job['kind'].removesuffix('+branches')}
        phases_plan, options = validate_tasks(job)
        if with_inputs != any(opt.get('inputs') for opt in options.values()) or (with_inputs and not phases):
            raise InvalidPipeline('Task inputs do not match the assignment marker')
        if with_coverage != any('min_coverage' in opt for opt in options.values()) or (with_coverage and not phases):
            raise InvalidPipeline('Coverage options do not match the assignment marker')
        repo, source, plan = prepare(job, work)
        validate_atom_sources(repo, options)
        scripts = archive_commands(repo, job['stages']) if job['kind'] == 'archive' else {}
    except Exception as exc:
        if phases:
            detail = str(exc) if isinstance(exc, InvalidPipeline) else type(exc).__name__
            callback('log', f'\n=== prepare ===\nPreparation failed: {detail}\n'.encode())
        raise
    if phases:
        callback('log', b'\n=== prepare ===\nSource digest verified and pipeline loaded.\n')
        progress('prepare', 'succeeded')
    primary = {'site': 'bundle', 'stack': 'frontend',
               'archive': 'build' if 'build' in job['stages'] else 'test'}[job['kind']]
    binary = work / 'devops'
    web = repo / 'frontend'
    env = {k: v for k, v in os.environ.items()
           if k not in ('ASSIGNMENT', 'CALLBACK_TOKEN', 'DEVOPS_INPUT_DIR', 'DEVOPS_JUNIT', 'DEVOPS_COVERAGE')
           and not k.startswith('CI_')}
    env.update(CGO_ENABLED='0', CI='true')
    elapsed = {}

    @contextmanager
    def setup(task):
        # Unpack just in time, including a browser's copy of a preceding
        # bundle. Only the primary producer's output survives task cleanup.
        kind = task.partition('.')[0]
        item = options.get(task, {})
        with tempfile.TemporaryDirectory(dir=work) as tmp:
            workspace = Path(tmp)
            if kind in ATOMS:
                checkout = workspace / 'repo'
                checkout.mkdir()
                unpack(source, checkout, source_alias=item.get('source_alias', ''))
                directory, cmds = atom_commands(kind, checkout, item)
                yield Stage(task, cmds, directory, item, workspace, test_reports=test_reports)
                return
            directory = repo
            if task != primary:
                directory = workspace / 'repo'
                directory.mkdir()
                unpack(source, directory)
            if scripts:
                yield Stage(task, scripts[kind], directory, item, directory.parent, test_reports=test_reports)
                return
            if kind == 'browser':
                (directory / 'dist').mkdir(exist_ok=True)
                (directory / 'dist/index.html').write_bytes(site_page(repo))
            output = binary if task == 'backend' else workspace / 'devops'
            yield Stage(task, commands(kind, directory, output), directory, item, test_reports=test_reports)

    outputs = TaskOutputs(options, primary) if with_inputs else None
    for phase in phases_plan:
        run_batch(phase, env, deadline, plan, source, elapsed, setup=setup, outputs=outputs)
    if phases:
        progress('archive', 'running')
    try:
        snapshot = outputs.snapshots.get(primary) if outputs else None
        report, artifact = archive_outputs(job, elapsed, repo, binary, web, snapshot)
    except Exception as exc:
        if phases:
            detail = str(exc) if isinstance(exc, InvalidPipeline) else type(exc).__name__
            callback('log', f'\n=== archive ===\nPackaging failed: {detail}\n'.encode())
        raise
    if phases:
        callback('log', f"\n=== archive ===\nZIP: {report['artifact_digest']}\n".encode())
    return {'artifact': base64.b64encode(artifact).decode(), 'report': report}


def archive_outputs(job, elapsed, repo, binary, web, primary_output=None):
    report = {**job, 'seconds': elapsed}
    report.pop('test_reports', None)
    if job['kind'] == 'archive':
        if 'build' in job['stages'] or 'test' in job['stages']:
            data = primary_output if primary_output is not None else archive_file(repo.parent / 'artifact.bin')
        else:
            # Publish a small allowlisted summary, never the assignment or
            # task options, which can contain project and task parameters.
            summary = {'commit': job['commit'], 'sha': job['sha'], 'status': 'succeeded',
                       'tasks': [{'id': task, 'seconds': elapsed[task], 'status': 'succeeded'}
                                 for task in job['stages']]}
            data = json.dumps(summary, indent=2).encode()
        artifact = package(data, 'artifact.bin')
    elif job['kind'] == 'site':
        artifact = package(site_page(repo))
    else:
        report['tag'] = 'ci-' + job['commit'][:12] + '-' + job['run_id'] + '-' + secrets.token_hex(3)
        report['bundle_digest'] = bundle(binary, web/'dist')
        page = ('<!doctype html><html lang="en"><meta charset="utf-8">'
                '<title>DevOps build manifest</title><h1>DevOps build manifest</h1>'
                '<pre>' + html.escape(json.dumps(report, indent=2)) + '</pre></html>').encode()
        artifact = package(page)
    report['artifact_digest'] = 'sha256:' + sha(artifact)
    return report, artifact


def main():
    if sys.argv[1:] == ['relay']:
        relay()
    elif sys.argv[1:] == ['build']:
        try:
            with tempfile.TemporaryDirectory(dir='/work') as tmp:
                result = execute(json.loads(os.environ['ASSIGNMENT']), Path(tmp))
        except Exception as exc:
            callback('finish', {'reason': 'Kubernetes Job failed: ' + type(exc).__name__})
            raise
        # A lost acknowledgement may follow a committed success. Never submit
        # a contradictory failure. The Worker reconciles an unreported Job.
        callback('finish', result)
    else:
        raise SystemExit('Expected relay or build')


if __name__ == '__main__':
    main()
