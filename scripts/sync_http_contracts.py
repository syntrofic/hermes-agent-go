#!/usr/bin/env python3
"""Inventory the statically registered dashboard HTTP and websocket routes."""
import argparse
import ast
import io
import json
import os
from pathlib import Path
import subprocess
import tarfile

ROOT = Path(__file__).resolve().parents[1]
REV = 'a6d60eda2aa6d0bf59189a79647ca8e35600a141'
OUT = ROOT / 'internal/server/testdata/routes.json'
VERBS = {'get', 'post', 'put', 'delete', 'patch', 'options', 'head', 'websocket', 'api_route'}


def contracts(source):
    files = ['web_routers', 'memory_oauth.py', 'dashboard_auth/routes.py', 'web_server_dashboard.py',
             'dashboard_auth/peer_pass.py', 'gateway_connections_oauth.py']
    tar = subprocess.check_output(['git', '-C', source, 'archive', '--format=tar', REV,
                                   *('hermes_cli/' + name for name in files)])
    with tarfile.open(fileobj=io.BytesIO(tar)) as archive:
        modules = {entry.name.removeprefix('hermes_cli/'): ast.parse(archive.extractfile(entry).read())
                   for entry in archive if entry.isfile() and entry.name.endswith('.py')}

    def constant(name, key):
        for node in modules[name].body:
            if isinstance(node, ast.Assign) and ast.unparse(node.targets[0]) == key:
                return ast.literal_eval(node.value)
        raise ValueError(key)

    routes = {}
    for name, module in sorted(modules.items()):
        for node in ast.walk(module):
            if not isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)):
                continue
            for decorator in node.decorator_list:
                if not isinstance(decorator, ast.Call) or not isinstance(decorator.func, ast.Attribute):
                    continue
                verb = decorator.func.attr
                if verb not in VERBS:
                    continue
                path = decorator.args[0]
                methods = [verb.upper()]
                if isinstance(path, ast.Constant):
                    path = path.value
                elif ast.unparse(path) == 'oauth.CALLBACK_PATH':
                    path = constant('gateway_connections_oauth.py', 'CALLBACK_PATH')
                elif isinstance(path, ast.BinOp) and ast.unparse(path.left) in ('_PREFIX', 'PEER_PREFIX'):
                    prefix = ast.unparse(path.left)
                    if prefix == 'PEER_PREFIX':
                        # Extract verbs from the permission table used to derive _METHODS.
                        table = next(n.value for n in module.body if isinstance(n, ast.AnnAssign)
                                     and ast.unparse(n.target) == '_ROUTES')
                        methods = sorted({n.elts[0].value for n in ast.walk(table) if isinstance(n, ast.Tuple)
                                          and len(n.elts) == 2 and isinstance(n.elts[0], ast.Constant)})
                        value = constant('dashboard_auth/peer_pass.py', prefix)
                    else:
                        value = constant(name, prefix)
                        if verb == 'api_route':
                            methods = constant(name, '_METHODS')
                    path = value + ast.literal_eval(path.right)
                else:
                    raise ValueError((name, ast.unparse(path)))
                if name == 'memory_oauth.py':
                    path = '/api/memory/providers' + path
                for method in methods:
                    assert method.lower() in VERBS and method != 'API_ROUTE' and path.startswith('/')
                    routes.setdefault(method + ' ' + path, []).append(f'{name}:{decorator.lineno}')
    return dict(sorted(routes.items()))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--upstream', default=os.environ.get('HERMES_SRC', '../src-hermes'))
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    result = contracts(args.upstream)
    data = json.dumps(result, indent=2, ensure_ascii=False) + '\n'
    if args.check:
        if data != OUT.read_text():
            raise SystemExit('Dashboard route inventory differs from pinned upstream')
    else:
        OUT.write_text(data)
    print(len(result), 'dashboard method/path pairs')


if __name__ == '__main__':
    main()
