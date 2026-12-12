#!/usr/bin/env python3
"""Replay the official desktop_project handler under isolated homes and callbacks."""
import json
import os
from pathlib import Path
import re
import sys
import tempfile

source, output = (Path(s).resolve() for s in sys.argv[1:3])
sys.path.insert(0, str(source))
ids = {}
steps = []
with tempfile.TemporaryDirectory() as root:
    root = str(Path(root).resolve())
    home = Path(root, '.hermes')
    home.mkdir()
    os.chdir(root)
    for key in list(os.environ):
        if key.startswith('HERMES_'):
            del os.environ[key]
    os.environ.update(HOME=root, HERMES_HOME=str(home), TERM='dumb', TZ='UTC')
    from tools import project_tools as pt
    from hermes_cli import projects_db as db

    def normalize(s):
        return re.sub(r'p_[0-9a-f]{8}', lambda m: ids.setdefault(m[0], f'<ID{len(ids)}>'), s.replace(root, '<HOME>'))

    def call(action, task='', move=None, **kwargs):
        def callback(tid, path, name):
            if move == 'error':
                raise ValueError('fixture unavailable')
            return move
        pt.set_project_workspace_callback(None if move is None else callback)
        args = dict(action=action, **kwargs)
        result = pt._handle_project(args, task_id=task)
        with db.connect_closing() as conn:
            active = db.get_active_id(conn)
        steps.append(dict(args=args,task=task,move=move,result=normalize(result),active=normalize(active or '')))

    call('unknown')
    call('list')
    call('create', name=' ')
    call('create', name='Alpha App', path='~/alpha')
    call('create', name='Clash', path='./alpha')
    call('create', name='Beta 测试', path='./beta')
    call('create', name='No folder')
    call('list')
    call('switch', name='unknown')
    call('switch', name='alpha app')
    call('switch', name='BETA', task='cli')
    call('list')
    call('switch', name='ALPHA-APP', task='live', move='pending')
    call('switch', name='alpha-app', task='live', move=True)
    call('list')
    call('switch', name='alpha-app', task='dead', move=False)
    call('switch', name='beta', task='live', move='error')
    call('switch', name='No folder', task='live', move=True)
    call('list')
output.write_text(json.dumps(steps, indent=1, ensure_ascii=False) + '\n')
print(len(steps), 'steps')
