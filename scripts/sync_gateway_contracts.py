#!/usr/bin/env python3
"""Extract every authenticated RPC field and event name from pinned OpenRPC."""
import argparse
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / 'internal/tuigateway/contracts/owner.json'
REV = 'a6d60eda2aa6d0bf59189a79647ca8e35600a141'
SPEC = 'apps/shared/src/gateway-contract.openrpc.json'


def extract(spec):
    schemas = spec['components']['schemas']
    result = {}
    for section, count in [('methods', 265), ('x-canonical-methods', 56),
                           ('x-canonical-namespaces', 1), ('x-server-requests', 16),
                           ('x-notifications', 80)]:
        names = sorted(x['name'] for x in spec[section])
        if len(names) != count or len(set(names)) != count:
            raise ValueError(f'Check the pinned {section} catalog')
        if section != 'methods':
            result[section] = names
    methods = {}
    for entry in spec['x-canonical-methods']:
        param = entry['params'][0]['schema']
        schema = schemas[param['$ref'].split('/')[-1]] if '$ref' in param else param
        methods[entry['name']] = dict(fields=sorted(schema['properties']),
                                      required=sorted(schema.get('required', [])))
    result['x-canonical-methods'] = methods
    return result


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    src = os.environ.get('HERMES_SRC', str(ROOT / 'src-hermes'))
    spec = json.loads(subprocess.check_output(['git', '-C', src, 'show', REV + ':' + SPEC]))
    encoded = json.dumps(extract(spec), indent=2, sort_keys=True) + '\n'
    if args.check:
        if OUT.read_text() != encoded:
            raise SystemExit('Outdated gateway contracts')
    else:
        OUT.write_text(encoded)
