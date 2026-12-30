"""Validate repository checks once, then run groups in isolated Job workspaces."""
import ctypes
import json
import os
from pathlib import Path
import re
import signal
import struct
import subprocess
import sys
import tempfile
import time
from typing import NamedTuple
from xml.parsers import expat


class InvalidPipeline(Exception):
    """Only emit static diagnostics, never raw input values."""


class CheckFailed(RuntimeError):
    pass


class Step(NamedTuple):
    name: str
    script: str
    enabled: bool
    environment: dict
    timeout: int


def require(ok, message):
    if not ok:
        raise InvalidPipeline(message)


def unique(pairs):
    obj = dict(pairs)
    require(len(obj) == len(pairs), 'Duplicate field')
    return obj


TASKS = {
    'stack': {'verify', 'contract', 'guards', 'backend', 'frontend'},
    'site': {'unit', 'bundle', 'browser'},
    'archive': {'build', 'test'},
}
SCRIPTS = {'shell': '.sh', 'python': '.py', 'node': '.mjs'}
TESTS = {'gotest': ['go', 'test', './...'], 'nodetest': ['/usr/bin/node', '--test']}
ATOMS = set(SCRIPTS) | set(TESTS) | {'files'}
SENSITIVE_TASK_KEY = re.compile('PASSWORD|PASSWD|SECRET|TOKEN|CREDENTIAL|PRIVATE_KEY|API_KEY')


def single_line(value, limit):
    return (isinstance(value, str) and len(value) <= limit
            and not re.search(r'[\x00-\x1f\x7f-\x9f\u2028\u2029]', value))


def validate_target(task, item, extras):
    kind = task.partition('.')[0]
    alias, path = item.get('source_alias', ''), item.get('path', '')
    if kind not in ATOMS:
        require(alias == path == '', 'Unexpected target for built-in task')
        return
    require(isinstance(alias, str) and (not alias or (
        re.fullmatch('[a-z][a-z0-9_-]{0,31}', alias) and isinstance(extras, list) and
        any(isinstance(extra, dict) and extra.get('alias') == alias for extra in extras))),
        'Expected an assigned source alias')
    if path == '' and kind in TESTS:
        return
    require(isinstance(path, str) and len(path) <= 200
            and re.fullmatch(r'[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*', path)
            and not {'.', '..', '.sources'}.intersection(path.split('/'))
            and path.endswith(SCRIPTS.get(kind, '')), 'Invalid repository task path or file extension')


def execution_plan(job, stages):
    groups = job.get('groups', [[task] for task in stages])
    require(isinstance(groups, list)
            and all(isinstance(group, list) and group for group in groups)
            and [task for group in groups for task in group] == stages,
            'Task groups must match the execution order')
    if 'branches' not in job:
        # Legacy groups run every node concurrently.
        plan = [[[task] for task in group] for group in groups]
    else:
        plan = job['branches']
    require(isinstance(plan, list) and len(plan) == len(groups),
            'Expected one branch plan per group')
    bundles, browsers = [], []
    for index, (phase, group) in enumerate(zip(plan, groups)):
        require(isinstance(phase, list) and 1 <= len(phase) <= 3
                and all(isinstance(branch, list) and branch for branch in phase)
                and [task for branch in phase for task in branch] == group,
                'Expected one to three serial branches matching each group')
        for lane, branch in enumerate(phase):
            for pos, task in enumerate(branch):
                kind = task.partition('.')[0]
                if kind == 'bundle':
                    bundles.append((index, lane, pos))
                elif kind == 'browser':
                    browsers.append((index, lane, pos))
    # Distinct branches of the same phase have no order, regardless of how
    # the canvas or the flattened task list happens to display them.
    for i, lane, pos in bundles:
        require(all(i < j or (i == j and lane == other and pos < offset)
                    for j, other, offset in browsers), 'All bundles must precede browser tasks')
    return plan


def validate_inputs(plan, options):
    # Each phase starts at a barrier. A task can read earlier phases and
    # earlier nodes in its own branch, never another concurrent branch.
    producers = set(SCRIPTS) | TASKS['archive']
    consumers = producers | set(TESTS)
    finished = set()
    for phase in plan:
        for branch in phase:
            ready = finished.copy()
            for task in branch:
                kind = task.partition('.')[0]
                inputs = options.get(task, {}).get('inputs', [])
                require(isinstance(inputs, list) and len(inputs) <= 8
                        and all(isinstance(ref, str) and ref in ready for ref in inputs)
                        and len(set(inputs)) == len(inputs),
                        f'{task}: expected up to eight distinct upstream script outputs')
                require(not inputs or kind in consumers, f'{task}: task cannot consume outputs')
                if kind in producers:
                    ready.add(task)
        finished.update(task for branch in phase for task in branch
                        if task.partition('.')[0] in producers)


def validate_tasks(job):
    """Check the exact Worker snapshot before using any task ID as a pathname."""
    kind = job.get('kind')
    required = TASKS.get(kind) if isinstance(kind, str) else None
    stages = job.get('stages')
    require(required and isinstance(stages, list) and 1 <= len(stages) <= 24,
            'Expected up to 24 tasks from a known template')
    allowed = required | ATOMS
    for task in stages:
        require(isinstance(task, str) and re.fullmatch(r'[a-z]+(?:\.(?:[2-9]|[1-9][0-9]))?', task)
                and task.partition('.')[0] in allowed, 'Invalid task instance')
    primaries = {task.partition('.')[0] for task in stages}
    required = primaries if kind == 'archive' else required | primaries
    require(len(set(stages)) == len(stages) and required <= set(stages),
            'All primary tasks are required and task IDs must be unique')
    plan = execution_plan(job, stages)
    options = job.get('task_options', {})
    require(isinstance(options, dict) and options.keys() <= set(stages), 'Unknown task option target')
    for task in stages:
        item = options.get(task, {})
        require(isinstance(item, dict), 'Invalid task options')
        validate_target(task, item, job.get('extra_sources', []))
        if task not in options:
            continue
        require(item.keys() - {'source_alias', 'path', 'inputs', 'min_coverage'} == {'name', 'timeout_seconds', 'parameters'},
                'Invalid task option fields')
        if 'min_coverage' in item:
            threshold = item['min_coverage']
            require(type(threshold) is int and 0 <= threshold <= 100,
                    'Minimum coverage must be an integer from 0 to 100')
            require(task.partition('.')[0] in set(SCRIPTS) | set(TESTS) | TASKS['archive'] | {'unit'},
                    'Expected a test or script task for coverage')
        require(single_line(item['name'], 64) and item['name'].strip(), 'Invalid task name')
        timeout = item['timeout_seconds']
        require(type(timeout) is int and 1 <= timeout <= 900, 'Task timeout must be 1 to 900 seconds')
        params = item['parameters']
        require(isinstance(params, dict) and len(params) <= 16, 'Expected up to 16 task parameters')
        for key, value in params.items():
            require(isinstance(key, str) and re.fullmatch('CI_[A-Z][A-Z0-9_]{0,31}', key)
                    and not SENSITIVE_TASK_KEY.search(key) and single_line(value, 256),
                    'Expected single-line non-secret CI_ parameters')
    validate_inputs(plan, options)
    # Go's encoding/json escapes <, > and & to six-byte Unicode sequences.
    encoded = json.dumps(options, ensure_ascii=False, separators=(',', ':')).encode()
    size = len(encoded) + 5 * sum(encoded.count(c) for c in b'<>&')
    require(size <= 64 * 1024, 'Task options exceed 64 KiB')
    return plan, options


INTERPRETERS = {
    '.py': [sys.executable, '-I', '-B'],
    '.sh': ['/bin/bash', '--noprofile', '--norc'],
    '.mjs': ['/usr/bin/node'],
}


def archive_commands(repo, stages):
    commands = {}
    for name in sorted(TASKS['archive'].intersection(stages)):
        candidates = [repo / '.devops' / (name + ext) for ext in INTERPRETERS]
        scripts = [path for path in candidates if path.exists() or path.is_symlink()]
        require(len(scripts) == 1, f'Expected exactly one .devops/{name}.sh, .py or .mjs script')
        script = scripts[0]
        require(script.is_file() and script.resolve() == script.absolute()
                and script.stat().st_nlink == 1 and script.stat().st_size > 0,
                f'Expected a nonempty regular .devops/{name} script')
        commands[name] = [INTERPRETERS[script.suffix] + [str(script.relative_to(repo))]]
    return commands


def validate_atom_sources(repo, options):
    # Check the immutable merged tree before running any repository code.
    for task, item in options.items():
        kind = task.partition('.')[0]
        alias = item.get('source_alias')
        checkout = repo / '.sources' / alias if alias else repo
        if alias:
            require(checkout.is_dir() and checkout.resolve() == checkout.absolute(),
                    'Assigned source directory is missing')
        if kind in SCRIPTS:
            script = checkout / item['path']
            require(script.is_file() and script.resolve() == script.absolute()
                    and script.stat().st_nlink == 1 and script.stat().st_size > 0,
                    f'Expected a nonempty regular script for {task}')


def atom_commands(kind, repo, options):
    path = options.get('path', '')
    if kind in TESTS:
        return repo / path, [TESTS[kind]]
    # A leading dash in a legal filename must never become an interpreter flag.
    filename = './' + path
    if kind == 'files':
        return repo, [['/usr/bin/test', flag, filename] for flag in ('-f', '-s')]
    return repo, [INTERPRETERS[SCRIPTS[kind]] + [filename]]


def case_text(value):
    require(isinstance(value, str), 'Invalid test case name or suite')
    text = ' '.join(re.sub(r'[\u202a-\u202e\u2066-\u2069]', '', value).split())
    require(single_line(text, 200) and not re.search(r'[\ud800-\udfff]', text),
            'Expected at most 200 characters per test case name or suite')
    return text


def add_case(cases, name, suite, status, seconds):
    require(len(cases) < 500, 'Report exceeds 500 test cases')
    name = case_text(name)
    require(name, 'Expected a nonempty test case name')
    require(type(seconds) in (int, float) and 0 <= seconds <= 86400, 'Invalid test case duration')
    cases.append(dict(name=name, suite=case_text(suite), status=status,
                      duration_ms=round(seconds * 1000)))


class GoTestEvents:
    """Decode go test -json incrementally, keeping only completed tests and text output."""
    outcomes = {'pass': 'passed', 'fail': 'failed', 'skip': 'skipped'}

    def __init__(self):
        self.cases = []
        self.pending = bytearray()
        self.dropping = False
        self.error = ''
        self.diagnostics = {}

    def buffer(self, key, text):
        # At most 32 active package/test tails, 16 KiB each, even with
        # concurrently running packages and thousands of parallel subtests.
        tail = self.diagnostics.pop(key, bytearray())
        if len(self.diagnostics) == 32:
            self.diagnostics.pop(next(iter(self.diagnostics)))
        tail.extend(text)
        del tail[:-16384]
        self.diagnostics[key] = tail

    def diagnostic(self, event, action):
        # -json enables verbose output, including t.Log from passing tests.
        # Release diagnostics only for failed tests in failed packages.
        package, test = event.get('Package'), event.get('Test')
        require(isinstance(package, str) and package.strip(), 'Missing Go test package')
        require(test is None or isinstance(test, str), 'Invalid Go test name')
        if len(package) > 1024 or test and len(test) > 1024:
            return b''
        key = (package, test)
        if action == 'output':
            output = event.get('Output')
            require(isinstance(output, str), 'Invalid Go test output')
            if event.get('OutputType') != 'frame':
                self.buffer(key, output.encode())
            return b''
        tail = self.diagnostics.pop(key, b'')
        if test is not None:
            if action == 'fail':
                self.buffer((package, None), f'--- FAIL: {test}\n'.encode() + tail)
            return b''
        if action == 'fail':
            return tail + f'FAIL\t{package}\n'.encode()
        if action == 'skip':
            return f'?   \t{package}\t[no test files]\n'.encode()
        return f'ok  \t{package}\n'.encode()

    def line(self):
        # The Go tool may write plain diagnostics to stderr before a build starts.
        if not self.pending.lstrip().startswith(b'{'):
            return self.pending + b'\n'
        try:
            event = json.loads(self.pending)
            action = event.get('Action')
            require(isinstance(action, str), 'Invalid Go test event')
            if action == 'build-output':
                output = event.get('Output')
                require(isinstance(output, str), 'Invalid Go test output')
                return output.encode()
            if action != 'output' and action not in self.outcomes:
                return b''
            text = self.diagnostic(event, action)
            # A parent and each subtest emit their own terminal event. Package
            # totals and compiler failures do not have a Test and are not cases.
            if not self.error and action in self.outcomes and 'Test' in event:
                add_case(self.cases, event['Test'], event['Package'],
                         self.outcomes[action], event.get('Elapsed', 0))
            return text
        except (ValueError, RecursionError):
            self.error = 'Malformed Go test event'
        except InvalidPipeline as exc:
            self.error = str(exc)
        return b''

    def feed(self, block):
        # Discard an oversized line through its newline, then resume log output.
        # At EOF the caller passes an empty block to flush any trailing text.
        output = bytearray()
        parts = block.split(b'\n')
        for i, part in enumerate(parts):
            if len(self.pending) + len(part) > 65536:
                self.error = 'Go test event exceeds 64 KiB'
                self.dropping = True
            if not self.dropping:
                self.pending.extend(part)
            if block and i == len(parts) - 1:
                break
            if not self.dropping and self.pending:
                output.extend(self.line())
            self.pending.clear()
            self.dropping = False
        return output

    def report(self):
        require(not self.error, self.error)
        require(self.cases, 'No completed Go test cases')
        return {'cases': self.cases}


class JUnit:
    """Stream only testcase identities and outcomes. Never retain failure text or properties."""
    def __init__(self, node):
        self.parents = []
        self.cases = []
        self.failures = 0
        self.skipped = 0
        self.node = node

    def doctype(self, *_):
        raise InvalidPipeline('JUnit must not contain DTDs or entity declarations')

    @staticmethod
    def status(attrs):
        values = {attrs.get(key, '').strip().lower() for key in ('status', 'result')}
        if 'error' in attrs or values & {'error', 'aborted', 'timeout', 'cancelled', 'canceled'}:
            return 'error'
        if 'failure' in attrs or values & {'fail', 'failed', 'failure'}:
            return 'failed'
        if values & {'skip', 'skipped', 'notrun', 'disabled', 'suppressed', 'todo'}:
            return 'skipped'
        require(values <= {'', 'pass', 'passed', 'success', 'run', 'completed', 'ok'},
                'Unsupported JUnit case status or result')
        return 'passed'

    def start(self, tag, attrs):
        tag = tag.rpartition(':')[2]
        parent = self.parents[-1][0] if self.parents else None
        require(len(self.parents) < 32, 'JUnit XML is too deeply nested')
        suites = ('testsuites', 'testsuite')
        require(parent or tag in suites, 'Expected a JUnit testsuite or testsuites document')
        tests = failures = errors = skipped = disabled = 0
        suite = ''
        if tag in suites:
            require(not parent or parent in suites, 'Invalid JUnit suite nesting')
            suite = case_text(attrs.get('name', ''))
            counts = [attrs.get(key, '0') for key in ('tests', 'failures', 'errors', 'skipped', 'disabled')]
            require(all(re.fullmatch('[0-9]{1,9}', n) for n in counts), 'Invalid JUnit suite counts')
            tests, failures, errors, skipped, disabled = map(int, counts)
        elif tag == 'testcase':
            # Node also emits top-level cases directly beneath testsuites.
            require(parent in suites, 'Invalid JUnit testcase nesting')
            self.node_skip = False
            add_case(self.cases, attrs.get('name', ''), attrs.get('classname') or self.parents[-1][1],
                     self.status(attrs), float(attrs.get('time', '0')))
        elif tag in ('failure', 'error', 'skipped'):
            require(parent == 'testcase', 'Expected a JUnit result inside a test case')
            case = self.cases[-1]
            if self.node and tag == 'skipped':
                self.node_skip = True
            if tag == 'error' or case['status'] not in ('failed', 'error'):
                case['status'] = 'failed' if tag == 'failure' else tag
        self.parents.append((tag, suite, self.failures + failures + errors,
                             self.skipped + max(skipped, disabled), len(self.cases) + tests))

    def end(self, _):
        tag, _, minimum, skipped, tests = self.parents.pop()
        if tag == 'testcase':
            case = self.cases[-1]
            if case['status'] in ('failed', 'error'):
                self.failures += 1
            # Node counts throwing TODO and skipped cases in XML failures
            # even though the test runner classifies them as non-blocking.
            if self.node_skip:
                case['status'] = 'skipped'
            if case['status'] == 'skipped':
                self.skipped += 1
        require(self.failures >= minimum and self.skipped >= skipped and len(self.cases) >= tests,
                'JUnit is missing test cases or outcomes')


def parse_junit(data, *, node=False):
    result = JUnit(node)
    # Leave namespace expansion off so large namespace URIs cannot multiply
    # the memory cost of parsing a bounded report.
    parser = expat.ParserCreate()
    parser.StartDoctypeDeclHandler = result.doctype
    parser.StartElementHandler = result.start
    parser.EndElementHandler = result.end
    try:
        parser.Parse(data.decode('utf-8'), True)
    except (expat.ExpatError, ValueError):
        raise InvalidPipeline('Expected valid UTF-8 JUnit XML and numeric durations') from None
    require(result.cases, 'JUnit contains no test cases')
    return {'cases': result.cases}


def parse_parameters(doc):
    parameters = doc.get('parameters', {})
    inputs = doc.get('inputs', {})
    require(isinstance(parameters, dict) and len(parameters) <= 12, 'Expected up to 12 parameters')
    require(isinstance(inputs, dict) and inputs.keys() <= parameters.keys(), 'Unknown input')
    values = {}
    for key, spec in parameters.items():
        require(re.fullmatch('[A-Z][A-Z0-9_]{0,31}', key)
                and not re.search('TOKEN|SECRET|PASSWORD|CREDENTIAL|PRIVATE_KEY', key),
                'Only non-secret uppercase parameters are allowed')
        require(isinstance(spec, dict) and spec.keys() == {'choices', 'default'},
                'Each parameter needs choices and a default')
        choices = spec['choices']
        require(isinstance(choices, list) and 1 <= len(choices) <= 16
                and all(isinstance(x, str) and re.fullmatch('[A-Za-z0-9][A-Za-z0-9_.-]{0,39}', x)
                        for x in choices)
                and len(set(choices)) == len(choices), 'Expected 1 to 16 unique choices')
        values[key] = inputs.get(key, spec['default'])
        require(spec['default'] in choices and values[key] in choices,
                'Default and input must belong to the declared choices')
    return values


def parse_step(item, repo, values, parameters, names):
    require(isinstance(item, dict) and item.keys() <= {'name', 'script', 'when', 'pass', 'timeout'},
            'Unexpected step field')
    name, script = item.get('name'), item.get('script')
    require(isinstance(name, str) and re.fullmatch('[A-Za-z][A-Za-z0-9_-]{0,31}', name)
            and name not in names, 'Step names must be unique identifiers')
    names.add(name)
    require(len(names) <= 24, 'At most 24 steps are allowed')
    require(isinstance(script, str) and re.fullmatch(r'[A-Za-z0-9][A-Za-z0-9_-]{0,63}\.(py|sh|mjs)', script),
            'Expected a .py, .sh or .mjs filename in .devops/steps/')
    path = repo / '.devops' / 'steps' / script
    require(path.is_file() and path.resolve() == path.absolute() and path.stat().st_size > 0,
            'Missing or invalid step file in .devops/steps/')
    when, expose = item.get('when', {}), item.get('pass', [])
    require(isinstance(when, dict) and all(k in values and v in parameters[k]['choices']
                                           for k, v in when.items()), 'Unknown condition or choice')
    require(isinstance(expose, list) and all(isinstance(k, str) and k in values for k in expose)
            and len(set(expose)) == len(expose), 'Only declared parameters can be passed')
    timeout = item.get('timeout', 60)
    require(type(timeout) is int and 1 <= timeout <= 300, 'Timeout must be 1 to 300 seconds')
    return Step(name, script, all(values[k] == v for k, v in when.items()),
                {'DEVOPS_PARAM_' + k: values[k] for k in expose}, timeout)


def load_plan(repo, stages):
    path = repo / '.devops' / 'pipeline.json'
    if not path.exists():
        return {}
    require(path.is_file() and path.stat().st_size <= 32768, 'Expected pipeline.json up to 32 KiB')
    try:
        doc = json.loads(path.read_text(encoding='utf-8'), object_pairs_hook=unique)
    except (ValueError, RecursionError) as exc:
        raise InvalidPipeline('Invalid UTF-8 JSON') from exc
    require(isinstance(doc, dict) and doc.keys() <= {'parameters', 'inputs', 'before'},
            'Unexpected pipeline field')
    values = parse_parameters(doc)
    before = doc.get('before')
    require(isinstance(before, dict) and before and before.keys() <= set(stages),
            'Expected checks under before using a stage from this template')
    plan, names = {}, set()
    for stage, entries in before.items():
        require(isinstance(entries, list) and entries, 'Expected a non-empty list of checks')
        plan[stage] = []
        for i, entry in enumerate(entries, 1):
            try:
                if isinstance(entry, dict) and 'parallel' in entry:
                    group = entry['parallel']
                    require(len(entry) == 1 and isinstance(group, list) and 2 <= len(group) <= 4,
                            'A parallel group needs 2 to 4 steps')
                else:
                    group = [entry]
                plan[stage].append([parse_step(x, repo, values, doc.get('parameters', {}), names)
                                    for x in group])
            except InvalidPipeline as exc:
                raise InvalidPipeline(f'before.{stage}[{i}]: {exc}') from exc
    return plan


def isolated_command(workspace, command):
    # Let Popen close inherited FDs before restricting /proc. Doing this in
    # preexec_fn forces a linear fallback up to the node's RLIMIT_NOFILE.
    return [sys.executable, '-I', '-B', str(Path(__file__).resolve()), str(workspace), *command]


def restrict_step(workspace):
    """Linux Landlock ABI 4. Fail closed, without extra capabilities or a privileged helper."""
    if sys.platform != 'linux' or os.uname().machine not in ('aarch64', 'x86_64'):
        raise OSError('Unsupported Job platform')
    libc = ctypes.CDLL(None, use_errno=True)
    # Linux UAPI: create_ruleset, add_rule, restrict_self. Restrict both
    # TCP operations (including relay access), and files through TRUNCATE.
    create, add, restrict = 444, 445, 446
    if libc.syscall(create, 0, 0, 1) < 4:
        raise OSError('Landlock ABI 4 required')
    files = (1 << 15) - 1
    read_exec = (1 << 0) | (1 << 2) | (1 << 3)
    rules = struct.pack('=QQ', files, 3)
    fd = libc.syscall(create, rules, len(rules), 0)
    if fd < 0:
        raise OSError('Cannot create sandbox')
    try:
        for path, allowed in [(workspace, files), ('/usr', read_exec), ('/bin', read_exec),
                              ('/lib', read_exec), ('/etc', read_exec), ('/dev/null', 6),
                              ('/dev/urandom', 4)]:
            parent = os.open(path, os.O_PATH | os.O_CLOEXEC)
            try:
                rule = struct.pack('=Qi', allowed, parent)
                if libc.syscall(add, fd, 1, rule, 0) != 0:
                    raise OSError('Cannot constrain workspace')
            finally:
                os.close(parent)
        if libc.prctl(38, 1, 0, 0, 0) != 0 or libc.syscall(restrict, fd, 0) != 0:
            raise OSError('Cannot enter sandbox')
    finally:
        os.close(fd)


def stop_process(child):
    try:
        os.killpg(child.pid, signal.SIGKILL)
    except ProcessLookupError:
        pass
    child.wait()


def run_group(group, source, unpack, deadline, record, *, check_canceled):
    # Separate snapshots prevent checks from altering the mandatory build,
    # a sibling's inputs or the dependency caches in /work.
    with tempfile.TemporaryDirectory(prefix='checks-') as tmp:
        active = {}
        ready = []
        for step in group:
            check_canceled()
            if not step.enabled:
                record(step.name, 'skipped')
                continue
            workspace = Path(tmp) / step.name
            repo = workspace / 'repo'
            repo.mkdir(parents=True)
            unpack(source, repo)
            ready.append((step, workspace, repo))
        try:
            for step, workspace, repo in ready:
                check_canceled()
                command = INTERPRETERS[Path(step.script).suffix]
                env = {'PATH': '/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin', 'CI': 'true',
                       'HOME': str(workspace), 'TMPDIR': str(workspace), **step.environment}
                start = time.monotonic()
                if start >= deadline:
                    raise CheckFailed('Build deadline exceeded')
                try:
                    cmd = isolated_command(workspace, command + ['.devops/steps/' + step.script])
                    child = subprocess.Popen(cmd,
                                             cwd=repo, env=env, start_new_session=True,
                                             stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                             stderr=subprocess.DEVNULL)
                except (OSError, subprocess.SubprocessError) as exc:
                    record(step.name, 'launch failed: check toolchain and Landlock ABI 4')
                    raise CheckFailed('Cannot launch check') from exc
                active[child] = (step, start)
                record(step.name, 'running')
            while active:
                check_canceled()
                for child, (step, start) in list(active.items()):
                    now = time.monotonic()
                    result = child.poll()
                    if result is None and now < min(deadline, start + step.timeout):
                        continue
                    stop_process(child)
                    del active[child]
                    state = 'timed out' if result is None else 'failed' if result else 'passed'
                    record(step.name, f'{state} ({now - start:.2f}s)')
                    if result != 0:
                        raise CheckFailed('Repository check failed')
                if active:
                    time.sleep(.05)
        finally:
            for child, (step, _) in active.items():
                stop_process(child)
                record(step.name, 'canceled')


if __name__ == '__main__':
    # The interpreter starts isolated from repository imports. Fail closed
    # before executing any program supplied by the source snapshot.
    try:
        restrict_step(Path(sys.argv[1]))
        os.execvp(sys.argv[2], sys.argv[2:])
    except OSError:
        sys.exit('Cannot launch script. Check the toolchain and Landlock ABI 4 support.')
