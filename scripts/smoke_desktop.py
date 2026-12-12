"""Verify a staged client and its actual ticket protocol without opening a GUI."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time

root = Path(__file__).resolve().parents[1]
desktop = root / 'dist/desktop/apps/desktop'
cli = root / 'dist/hermes'
src = Path(os.environ.get("HERMES_SRC", root / "src-hermes"))
bridge = (src / 'apps/desktop/electron/local-gateway-python.ts').read_text()
script = bridge.split('const TICKET_SCRIPT = '+chr(96))[1].split(chr(96))[0].replace('\\\\', '\\')
launchers = list((desktop/'release').glob('mac*/Hermes.app/Contents/Resources/hermes-go/hermes'))
launchers += list((desktop/'release').glob('linux*-unpacked/resources/hermes-go/hermes'))
assert len(launchers) == 1, 'missing packaged Go backend'
assert 'hermes-go' in (desktop/'dist/electron-main.mjs').read_text()
with tempfile.TemporaryDirectory() as tmp:
    home = Path(tmp).resolve() / '.hermes'
    home.mkdir(mode=0o700)
    (home / 'config.yaml').write_text('gateway:\n  unmanaged_idle_exit_seconds: 2\n')
    env = dict(HOME=tmp, HERMES_HOME=str(home), PATH='/usr/bin:/bin', NO_COLOR='1', TMPDIR=tmp)
    def call(cmd, data=None):
        return subprocess.run(cmd, cwd=tmp, input=data, env=env, text=True, capture_output=True,
                              timeout=20, check=True).stdout
    for mode in ([], ['--source']):
        assert 'not launching' in call([cli, 'desktop', '--skip-build', '--build-only', *mode])
    binary = launchers[0]
    runtime = json.loads(call([binary, '--print-runtime-command']))
    assert runtime == [str(binary)]
    owner = subprocess.Popen([binary,'gateway','run','--idle-exit'],env=env,cwd=tmp,
                             stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    try:
        for _ in range(100):
            if (home/'gateway.lock').exists():
                break
            time.sleep(.05)
        endpoint = json.loads(call([binary,'gateway','ensure','--json','--timeout','4']))['endpoint']
        requests = [dict(endpoint=endpoint,id=i,purpose=p)
                    for i,p in enumerate(('interactive','native-http','unsupported'))]
        data = ''.join(json.dumps(r)+'\n' for r in requests)
        results = [json.loads(line) for line in call([*runtime,'-P','-u','-c',script],data).splitlines()]
        assert len(results)==3 and results[0]['ticket']!=results[1]['ticket']
        assert 'error' in results[2] and 'ticket' not in results[2]
    finally:
        owner.terminate()
        try:
            owner.wait(timeout=5)
        except subprocess.TimeoutExpired:
            owner.kill()
            owner.wait()
print('Verified packaged Go runtime, both build-only paths and desktop ticket bridge.')
