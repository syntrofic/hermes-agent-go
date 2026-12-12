#!/usr/bin/env python3
"""Account for every entry of the pinned tree, even unported and non-code files."""
import argparse
import collections
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
COMMIT = 'a6d60eda2aa6d0bf59189a79647ca8e35600a141'
TREE = '2ff79868c0292a25e97655bb836fc5d36c1839a8'
COUNT = 28401
BUNDLE = ROOT / 'internal/skills/bundled'
REPORT = ROOT / 'docs/UPSTREAM_SCOPE.md'


def inventory(src):
    def git(*args):
        return subprocess.check_output(['git', '-C', src, *args])
    if git('rev-parse', COMMIT + '^{tree}').decode().strip() != TREE:
        raise ValueError('unexpected tree for v0.23.6')
    raw = git('ls-tree', '-rz', COMMIT).split(b'\0')
    assert raw.pop() == b''
    if len(raw) != COUNT:
        raise ValueError(f'expected {COUNT} tracked paths, found {len(raw)}')
    modes = set(json.loads((BUNDLE / 'data_modes.json').read_text())['executable'])
    catalog = ROOT / 'internal/mcp/catalog_v0236.json'
    manifests = json.loads(catalog.read_text()) if catalog.is_file() else {}
    for line in raw:
        head, name = line.decode().split('\t', 1)
        mode, kind, oid = head.split()
        row = dict(path=name, source=oid, mode=mode, kind=kind, status='unverified')
        # Never equate translation with a matching file name. Only credit direct
        # resources if their Git blob and installed executable bit both match.
        target = None
        if name.startswith('skills/'):
            rel = name[len('skills/'):]
            target, executable = BUNDLE / 'data' / rel, rel in modes
        elif name.startswith('locales/'):
            target, executable = ROOT / 'internal/locales/data' / name[len('locales/'):], False
        elif name == 'LICENSE':
            target, executable = ROOT / name, False
        elif name.startswith('optional-mcps/') and name.endswith('/manifest.yaml'):
            key = name[len('optional-mcps/'):-len('/manifest.yaml')]
            if key in manifests and kind == 'blob' and mode == '100644':
                data = manifests[key].encode()
                if hashlib.sha1(b'blob %d\0' % len(data) + data).hexdigest() == oid:
                    row.update(status='identical', destination=catalog.relative_to(ROOT).as_posix() + '#/' + key)
        if target and target.is_file() and not target.is_symlink() and kind == 'blob':
            data = target.read_bytes()
            digest = hashlib.sha1(b'blob %d\0' % len(data) + data).hexdigest()
            if digest == oid and mode == ('100755' if executable else '100644'):
                row.update(status='identical', destination=target.relative_to(ROOT).as_posix())
        yield row


def summary(entries):
    groups = collections.defaultdict(collections.Counter)
    total = collections.Counter()
    for e in entries:
        p = e['path']
        folder = p.partition('/')[0] if '/' in p else '(root)'
        suffix = Path(p).suffix
        counts = collections.Counter(paths=1, python=int(suffix == '.py'),
                                     ts=int(suffix in ('.ts', '.tsx')),
                                     identical=int(e['status'] == 'identical'))
        groups[folder].update(counts)
        total.update(counts)
    lines = [
        '# Upstream file inventory', '',
        f'Hermes Agent v0.23.6 at `{COMMIT}` has {len(entries):,} tracked paths.',
        f'The Git tree is `{TREE}`.', '',
        'This table counts all source files, tests, assets, symlinks and submodules.',
        'The identical column only credits direct copies with verified content and mode.',
        'Unverified includes both Go translations and outstanding work. File counts',
        'do not establish behavioral equivalence. See [REMAINING](REMAINING.md) for checks.', '',
        'Run `python3 scripts/audit_migration.py --manifest /tmp/hermes-scope.jsonl --check`',
        'with `HERMES_SRC` pointing to a checkout containing the pinned commit.',
        'Each JSON line records a source path, Git object, mode, type and verification status.', '',
        '| Directory | Paths | Python | TS / TSX | Identical | Unverified |',
        '| --- | ---: | ---: | ---: | ---: | ---: |',
    ]
    for name, count in [*sorted(groups.items()), ('**All**', total)]:
        lines.append('| {} | {} | {} | {} | {} | {} |'.format(
            name, count['paths'], count['python'], count['ts'], count['identical'],
            count['paths'] - count['identical']))
    return '\n'.join(lines) + '\n'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--upstream', default=os.environ.get('HERMES_SRC', '../src-hermes'))
    parser.add_argument('--manifest', type=Path)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    rows = list(inventory(args.upstream))
    if len({e['path'] for e in rows}) != COUNT:
        sys.exit('duplicate or missing upstream entry')
    if args.manifest:
        with args.manifest.open('w', encoding='utf-8') as out:
            for e in rows:
                print(json.dumps(e, ensure_ascii=False), file=out)
    report = summary(rows)
    if args.check:
        if report != REPORT.read_text():
            sys.exit('UPSTREAM_SCOPE.md is out of date')
    else:
        REPORT.write_text(report)
    print(report.splitlines()[-1])


if __name__ == '__main__':
    main()
