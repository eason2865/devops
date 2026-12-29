#!/usr/bin/env bash
set -euo pipefail
if [[ $# == 3 && $1 == deploy ]]; then shift; fi
if ! [[ $# == 2 || ( $# == 1 && $1 == rollback ) ]]; then
  echo 'usage: scripts/site.sh [deploy] ZIP sha256:HEX | scripts/site.sh rollback' >&2
  exit 2
fi

# Use the standard library to verify and read the same bounded byte snapshot.
# No extraction paths, file permissions or commands come from the archive.
root=$(cd "$(dirname "$0")/.." && pwd -P)
exec python3 -I -S - "$root/.local" "$@" <<'PY'
import fcntl, hashlib, io, stat, sys, subprocess, zipfile, zlib
from pathlib import Path

base = Path(sys.argv[1])
limit = 1024 * 1024

def read(path, maximum):
    if path.is_symlink() or not path.is_file():
        raise ValueError(f'missing or invalid regular file: {path}')
    with path.open('rb') as stream:
        data = stream.read(maximum + 1)
    if not data or len(data) > maximum:
        raise ValueError(f'empty or oversized file: {path}')
    return data

def unpack(path, expected):
    data = read(path, 2 * limit)
    if 'sha256:' + hashlib.sha256(data).hexdigest() != expected:
        raise ValueError('ZIP digest mismatch')
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        entries = archive.infolist()
        if len(entries) != 1 or entries[0].orig_filename != 'index.html':
            raise ValueError('expected only index.html')
        item = entries[0]
        if (stat.S_IFMT(item.external_attr >> 16) not in (0, stat.S_IFREG)
                or item.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)
                or not 0 < item.file_size <= limit):
            raise ValueError('invalid index.html entry')
        return archive.read(item)

# Keep the temporary page, backup, and active page on the same Docker volume.
# Only a fixed shell program and a locally calculated checksum cross the boundary.
publish = """
cd /srv/site
temp=$(mktemp .page.XXXXXX)
trap 'rm "$temp" 2>/dev/null || true' EXIT
cat > "$temp"
printf '%s  %s\n' "$1" "$temp" | sha256sum -c -
chmod 644 "$temp"
if cmp -s index.html "$temp"; then echo 'Already deployed'; exit 0; fi
cp index.html .previous.next
mv .previous.next .previous
mv "$temp" index.html
echo 'Published index.html'
"""
restore = 'cd /srv/site && test -f .previous && mv .previous index.html && echo "Restored previous index.html"'
try:
    with (base / 'site.lock').open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        cmd = [str(base.parent / 'scripts/stack.sh'), 'compose', 'exec', '-T', 'site', 'sh', '-ec']
        if len(sys.argv) == 3:
            subprocess.run(cmd+[restore], check=True)
        else:
            html = unpack(Path(sys.argv[2]), sys.argv[3])
            subprocess.run(cmd+[publish, 'publish', hashlib.sha256(html).hexdigest()], input=html, check=True)
except (OSError, RuntimeError, ValueError, zipfile.BadZipFile, zlib.error, subprocess.CalledProcessError) as exc:
    sys.exit(f'site: {exc}')
PY
