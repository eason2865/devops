"""Summarize one bounded task report. Do not forward source paths or raw XML."""
import io
import re
from xml.parsers import expat

from pipeline import InvalidPipeline, require


def count(value):
    require(value and re.fullmatch('[0-9]{1,10}', value), 'Expected a non-negative coverage count')
    return int(value)


def xml_counts(text):
    depth = 0
    result = None
    root = None
    declared = None

    def doctype(name, system, public, subset):
        nonlocal declared
        # Standard JaCoCo and Cobertura reports declare an external DTD.
        # Do not load it, expand custom entities or allow an internal subset.
        require(system and not subset, 'Invalid coverage XML doctype')
        declared = name

    def skipped(*_):
        raise InvalidPipeline('Unsupported coverage XML entity')

    def start(name, attrs):
        nonlocal depth, root, result
        depth += 1
        require(depth <= 32, 'Coverage XML is too deeply nested')
        if depth == 1:
            root = name
            require(root in ('report', 'coverage') and declared in (None, root), 'Expected JaCoCo or Cobertura XML')
            if root == 'coverage':
                result = 'cobertura', count(attrs.get('lines-covered')), count(attrs.get('lines-valid'))
        # Nested JaCoCo counters roll up into the report's own LINE counter.
        if root == 'report' and depth == 2 and name == 'counter' and attrs.get('type') == 'LINE':
            require(result is None, 'Duplicate JaCoCo LINE counter')
            covered = count(attrs.get('covered'))
            result = 'jacoco', covered, covered + count(attrs.get('missed'))

    def end(name):
        nonlocal depth
        depth -= 1

    parser = expat.ParserCreate()
    parser.StartDoctypeDeclHandler = doctype
    parser.SkippedEntityHandler = skipped
    parser.StartElementHandler = start
    parser.EndElementHandler = end
    parser.Parse(text, True)
    require(result is not None, 'Missing report-level JaCoCo LINE counter')
    return result


def go_counts(stream):
    require(next(stream).strip() in ('mode: set', 'mode: count', 'mode: atomic'),
            'Unsupported Go coverage mode')
    # The same block may appear in profiles of multiple tested packages.
    blocks = {}
    covered = total = 0
    for row in stream:
        block = re.fullmatch(r'(.+:[0-9]+\.[0-9]+,[0-9]+\.[0-9]+) ([0-9]+) ([0-9]{1,20})', row.strip())
        require(block, 'Malformed Go coverage block')
        key, size, hits = block.groups()
        size, hit = count(size), int(hits) > 0
        previous, seen = blocks.get(key, (size, False))
        require(size == previous, 'Conflicting Go coverage blocks')
        if key not in blocks:
            total += size
        if hit and not seen:
            covered += size
        blocks[key] = size, hit or seen
    return 'go', covered, total


def lcov_counts(stream, node):
    # Count distinct DA entries per source and check optional LF/LH summaries.
    # Require merged records to avoid double-counting overlapping test runs.
    sources = set()
    opened = False
    covered = total = 0
    for row in stream:
        row = row.strip()
        if not row:
            continue
        if row == 'end_of_record':
            require(opened, 'Unexpected LCOV record end')
            # Node counts ignored lines in both LF and LH but omits their DA.
            ignored = summary.get('LF', len(lines)) - len(lines) if node else 0
            require(ignored >= 0 and summary.get('LF', len(lines)) == len(lines) + ignored
                    and summary.get('LH', hits) == hits + ignored, 'Inconsistent LCOV summary')
            covered += hits + ignored
            total += len(lines) + ignored
            opened = False
            continue
        key, sep, value = row.partition(':')
        require(sep, 'Malformed LCOV record')
        if key == 'TN':
            require(not opened, 'Unexpected LCOV test name')
        elif key == 'SF':
            require(not opened and value and value not in sources, 'Expected one LCOV record per source')
            sources.add(value)
            opened = True
            lines, hits, summary = set(), 0, {}
        else:
            require(opened, 'Missing LCOV source')
            if key in ('LF', 'LH'):
                require(key not in summary, 'Duplicate LCOV summary')
                summary[key] = count(value)
            elif key == 'DA':
                fields = value.split(',', 2)
                require(len(fields) >= 2, 'Malformed LCOV line')
                line = count(fields[0])
                require(line and line not in lines and re.fullmatch('[0-9]{1,20}', fields[1]),
                        'Invalid or duplicate LCOV line')
                lines.add(line)
                hits += int(fields[1]) > 0
            else:
                require(key in ('VER', 'FN', 'FNDA', 'FNL', 'FNA', 'FNF', 'FNH', 'BRDA', 'BRF', 'BRH',
                                'MCDC', 'MCDCF', 'MCDCH'), 'Unsupported LCOV entry')
    require(not opened, 'Incomplete LCOV record')
    return 'lcov', covered, total


def parse_coverage(data, *, node=False):
    try:
        text = data.decode('utf-8-sig').strip()
        if text.startswith('<'):
            kind, covered, total = xml_counts(text)
        elif text.startswith('mode:'):
            kind, covered, total = go_counts(io.StringIO(text))
        else:
            kind, covered, total = lcov_counts(io.StringIO(text), node)
    except (UnicodeError, expat.ExpatError, ValueError):
        raise InvalidPipeline('Expected a valid UTF-8 coverage report') from None
    require(0 < total <= 1_000_000_000 and covered <= total, 'Invalid or empty coverage totals')
    return dict(format=kind, covered=covered, total=total)
