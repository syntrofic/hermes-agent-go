#!/usr/bin/env python3
"""Record project CLI results and SQL state from v0.23.6 in a disposable profile."""
import argparse
from contextlib import redirect_stdout, redirect_stderr, closing
import io
import json
import os
from pathlib import Path
import re
import shlex
import sqlite3
import sys
import tempfile

source, dest = (Path(p).resolve() for p in sys.argv[1:3])
schema = Path(sys.argv[3]).resolve() if len(sys.argv) > 3 else None
sys.path.insert(0, str(source))
steps = [
    '', 'list', 'show missing', 'create "  "', 'create Example --slug _bad',
    'create "Alpha Tools" /tmp/proj/a /tmp/proj/b /tmp/proj/a --board DEFAULT --description "About Alpha" --use',
    'ls', 'show ALPHA-TOOLS', 'create Clash /tmp/proj/a',
    'create "Alpha Tools" /tmp/proj/c --primary /tmp/proj/d --icon cli --color green',
    'add-folder alpha-tools /tmp/proj/e --label extra --primary',
    'add-folder alpha-tools /tmp/proj/e --label "new label"',
    'set-primary alpha-tools /tmp/proj/other', 'show alpha-tools',
    'set-primary alpha-tools /tmp/proj/b', 'remove-folder alpha-tools /tmp/proj/b',
    'remove-folder alpha-tools /tmp/proj/b', 'rename alpha-tools "  New Title   "',
    'rename alpha-tools " "', 'bind-board alpha-tools default', 'bind-board alpha-tools bad/slug',
    'bind-board alpha-tools', 'use alpha-tools-2', 'archive alpha-tools-2', 'list', 'list --all',
    'show alpha-tools-2', 'restore alpha-tools-2', 'use', 'use unknown', 'list',
    'create "非拉丁" --use', 'add-folder project ~/repo', 'remove-folder project ~/repo', 'show project',
]
records = []
with tempfile.TemporaryDirectory() as temp:
    root = str(Path(temp).resolve())
    home = Path(root, '.hermes')
    home.mkdir()
    os.chdir(root)
    for key in list(os.environ):
        if key.startswith('HERMES_'):
            del os.environ[key]
    os.environ.update(HOME=root, HERMES_HOME=str(home), HERMES_KANBAN_HOME=str(home),
                      COLUMNS='100', NO_COLOR='1', TERM='dumb', TZ='UTC')
    from hermes_cli import projects_cmd, projects_db
    if schema is not None:
        schema.write_text(projects_db.SCHEMA_SQL)
    parser = argparse.ArgumentParser(prog='hermes')
    projects_cmd.build_parser(parser.add_subparsers())
    ids = {}
    def normalize(s):
        return re.sub(r'p_[0-9a-f]{8}', lambda m: ids.setdefault(m[0], f'<ID{len(ids)}>'), s.replace(root, '<HOME>'))
    for step in steps:
        argv = ['project', *shlex.split(step)]
        ns = parser.parse_args(argv)
        out, err = io.StringIO(), io.StringIO()
        with redirect_stdout(out), redirect_stderr(err):
            code = projects_cmd.projects_command(ns)
        state = {}
        if (home / 'projects.db').exists():
            with closing(sqlite3.connect(home / 'projects.db')) as db:
                for table, cols in [
                    ('projects','id,slug,name,description,icon,color,board_slug,primary_path,archived'),
                    ('project_folders','project_id,path,label,is_primary'),
                    ('project_meta','key,value'),
                ]:
                    state[table] = [list(row) for row in db.execute(f'SELECT {cols} FROM {table} ORDER BY rowid')]
        records.append(json.loads(normalize(json.dumps(dict(argv=argv, code=code, stdout=out.getvalue(),
                       stderr=err.getvalue(),state=state),ensure_ascii=False))))
dest.write_text(json.dumps(records, ensure_ascii=False, indent=1) + '\n')
print(len(records),'steps')
