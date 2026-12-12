#!/usr/bin/env python3
"""Run v0.23.6 tool handlers against a new disposable board, with no model or network."""
import argparse
import json
import os
from pathlib import Path
import sys
import tempfile

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('source', type=Path)
parser.add_argument('output', type=Path)
args = parser.parse_args()
sys.path.insert(0, str(args.source.resolve()))
output = args.output.resolve()
rows = []
with tempfile.TemporaryDirectory() as temp:
    for key in list(os.environ):
        if key.startswith(('HERMES_', 'KANBAN_')):
            del os.environ[key]
    root = Path(temp) / '.hermes'
    root.mkdir()
    os.environ.update(HOME=temp, HERMES_HOME=str(root), HERMES_KANBAN_HOME=str(root),
                      TZ='UTC', HERMES_PROFILE_NAME='default', NO_COLOR='1')
    os.chdir(temp)
    from tools import kanban_tools as tools
    from hermes_cli.kanban_db_boards import create_board
    create_board("other")
    names = {}
    def call(method, save=None, **kw):
        params = json.loads(substitute(json.dumps(kw), names))
        raw = getattr(tools, '_handle_' + method)(params)
        data = json.loads(raw)
        if save:
            names[save] = data['task_id']
        result = substitute(raw, {v: k for k, v in names.items()}).replace(str(root), '<ROOT>')
        rows.append(dict(name='kanban_' + method, args=kw, save=save, result=normalize(json.loads(result))))

    def substitute(text, pairs):
        for k, v in pairs.items():
            text = text.replace(k, v)
        return text

    def normalize(value):
        if isinstance(value, dict):
            return {k: ('<TIME>' if k in ('created_at','completed_at','started_at','ended_at') and v is not None else normalize(v))
                    for k, v in value.items()}
        if isinstance(value, list):
            return list(map(normalize, value))
        return value

    for op in ['show','list','create','link','comment','unblock','block','schedule','heartbeat',
               'request_review','request_changes','complete','attach','attach_url','attachments']:
        call(op)
    call('list', limit=0)
    call('list', limit='invalid')
    call('list', limit=201)
    call('list', include_archived='xyz')
    call('show', task_id='unknown')
    call('show', task_id='test', board='../other')
    call('create', title='Unassigned')
    call('create', title='x', assignee='builder', provider='provider')
    call('comment', task_id='unknown', body='body', author='somebody')
    call('create', '<FIRST>', title='First', assignee='builder', priority=10, body='sample')
    call('create', '<SECOND>', title='Second', assignee='builder', priority=1)
    call('list', limit=1)
    call('list', assignee='builder', include_archived='false')
    call('show', task_id='<FIRST>')
    call('link', parent_id='<FIRST>', child_id='<SECOND>')
    call('link', parent_id='<SECOND>', child_id='<FIRST>')
    call('list', status='todo')
    call('comment', task_id='<FIRST>', body='sample note')
    call('comment', task_id='<FIRST>', body='  ')
    call('heartbeat', task_id='<FIRST>', note='test')
    call('block', task_id='<FIRST>', reason='input needed', kind='bogus')
    call('block', task_id='<FIRST>', reason='input needed', kind='dependency')
    call('unblock', task_id='<FIRST>')
    call('schedule', task_id='<SECOND>', reason='  later  ')
    call('attach', task_id='<FIRST>', filename='sample.txt', content_base64='dGVzdA==', content_type='text/plain')
    call('attachments', task_id='<FIRST>')
    call('attach_url', task_id='<FIRST>', url='file:///etc/passwd')
    call('request_changes', task_id='<FIRST>', reason='Try again')
    call('request_review', task_id='<FIRST>', summary='Please review')
    call('complete', task_id='<FIRST>', summary='Done')
    call('list')
    call('list', board='missing')
    call('list', board='other')
    call('create', '<OTHER>', title='Other board', assignee='builder', board='other')
    call('list', board='other')
    call('attachments', task_id='<OTHER>')
    call('list', limit='50')
output.write_text(json.dumps(rows, ensure_ascii=False, indent=2) + '\n')
print(f'{len(rows)} steps')
