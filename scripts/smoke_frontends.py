#!/usr/bin/env python3
"""Exercise dist/hermes, the actual Ink bundle and the dashboard in an empty profile."""
import contextlib
import fcntl
import http.server
import json
import os
from pathlib import Path
import pty
import re
import select
import shutil
import signal
import struct
import subprocess
import tempfile
import termios
import threading
import time
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
HERMES = ROOT / 'dist/hermes'


class LocalModel(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        document = json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        self.server.history.append([msg['content'] for msg in document['messages']
                                    if msg['role'] != 'system'])
        self.send_response(200)
        self.send_header('Content-Type', 'text/event-stream')
        self.end_headers()
        for text in ['LOCAL', '_ANSWER']:
            data = dict(choices=[dict(delta=dict(content=text))])
            self.wfile.write(b'data: ' + json.dumps(data).encode() + b'\n\n')
            self.wfile.flush()
        self.wfile.write(b'data: [DONE]\n\n')


@contextlib.contextmanager
def run(env, *args, **kwargs):
    proc = subprocess.Popen([str(HERMES), *args], env=env, cwd=env['HOME'],
                            start_new_session=True, **kwargs)
    try:
        yield proc
    finally:
        if proc.poll() is None:
            os.killpg(proc.pid, signal.SIGTERM)
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                os.killpg(proc.pid, signal.SIGKILL)
                proc.wait()


def wait_for(proc, condition, timeout=20):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if condition():
            return
        if proc.poll() is not None:
            raise RuntimeError(f'{proc.args[1]} exited early with code {proc.returncode}')
        time.sleep(0.05)
    raise TimeoutError('process did not become ready')


def check_dashboard(env):
    ready = Path(env['HOME']) / 'ready.json'
    env = dict(env, HERMES_DESKTOP_READY_FILE=str(ready))
    with run(env, 'dashboard', '--port', '0', '--no-open', stdout=subprocess.DEVNULL) as proc:
        wait_for(proc, ready.exists)
        base = 'http://127.0.0.1:' + str(json.loads(ready.read_text())['port'])
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        with opener.open(base + '/', timeout=5) as page:
            html = page.read().decode()
            assert page.headers['Cache-Control'] == 'no-store'
        token = re.search(r'window.__HERMES_SESSION_TOKEN__="([^"]+)"', html).group(1)
        scripts = re.findall(r'src="(/assets/[^"]+\.js)"', html)
        assert scripts
        for path in scripts:
            with opener.open(base + path, timeout=5) as response:
                assert len(response.read()) > 1000
        request = urllib.request.Request(base + '/api/host/identity',
                                         headers={'X-Hermes-Session-Token': token})
        with opener.open(request, timeout=5) as response:
            identity = json.load(response)
            assert identity['role'] == 'dashboard' and identity['servesSpa']
        home = Path(env['HERMES_HOME'])
        profile = home / 'profiles/work'
        for directory in (home, profile):
            skill = directory / 'skills/journey-example'
            skill.mkdir(parents=True)
            (skill / 'SKILL.md').write_text("---\\nname: journey-example\\ndescription: local test\\n---\\nBody\\n")
            (directory / 'skills/.usage.json').write_text('{"journey-example":{"created_by":"agent"}}')
        (profile / 'config.yaml').write_text('{}\\n')
        subprocess.run(['node', ROOT / 'scripts/smoke_console.mjs'], env=env, check=True,
                       input=json.dumps(dict(base=base, token=token, profileHome=str(profile))),
                       text=True, timeout=25)
        assert 'skin:' not in (home / 'config.yaml').read_text()
        request = urllib.request.Request(base + '/api/learning/node?profile=work',
            headers={'X-Hermes-Session-Token': token, 'Content-Type':'application/json'},
            data=b'{"id":"journey-example"}', method='DELETE')
        with opener.open(request, timeout=10) as response:
            assert json.load(response)['ok']
        assert (profile / 'skills/.archive/journey-example/SKILL.md').exists()
        assert (home / 'skills/journey-example/SKILL.md').exists()
    print('Verified dashboard bootstrap, JavaScript, identity, console confirmation and scoped archive.')


def check_ink(env, model):
    home = Path(env['HERMES_HOME'])
    with run(env, 'gateway', 'run', stdout=subprocess.DEVNULL) as gw:
        wait_for(gw, lambda: any(home.glob('gateway.sock*')))
        master, slave = pty.openpty()
        fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack('HHHH', 36, 110, 0, 0))
        output = bytearray()
        try:
            with run(env, '--tui', stdin=slave, stdout=slave, stderr=slave) as ui:
                def until(condition):
                    deadline = time.monotonic() + 25
                    while time.monotonic() < deadline:
                        if condition():
                            return
                        if select.select([master], [], [], 0.1)[0]:
                            data = os.read(master, 65536)
                            if not data:
                                break
                            output.extend(data)
                        if ui.poll() is not None and not condition():
                            break
                    raise RuntimeError(f'Ink did not advance after {len(model.history)} requests')

                until(lambda: '❯'.encode() in output)
                for n, query in enumerate([b'pingtest', b'againtest'], start=1):
                    time.sleep(0.7)
                    os.write(master, query)
                    time.sleep(0.15)
                    offset = len(output)
                    os.write(master, b'\r')
                    until(lambda: len(model.history) >= n and b'LOCAL_ANSWER' in output[offset:])
                time.sleep(0.5)
                os.write(master, b'/quit\r')
                until(lambda: ui.poll() is not None)
                assert ui.returncode == 0
        finally:
            os.close(master)
            os.close(slave)
    assert model.history == [['pingtest'], ['pingtest', 'LOCAL_ANSWER', 'againtest']]
    assert b'unknown method' not in output and b'doesnotprovide' not in output
    print('Verified Ink over a PTY, two local model turns, replay and clean exit.')


if __name__ == '__main__':
    node = shutil.which('node')
    if not node or not HERMES.is_file():
        raise SystemExit('Build dist/hermes and the frontends, and add Node to PATH first.')
    with tempfile.TemporaryDirectory() as d, http.server.ThreadingHTTPServer(('127.0.0.1', 0), LocalModel) as model:
        model.history = []
        threading.Thread(target=model.serve_forever, daemon=True).start()
        try:
            home = Path(d) / '.hermes'
            home.mkdir(mode=0o700)
            (home / 'config.yaml').write_text('model: mock-model\ngateway:\n  unmanaged_idle_exit_seconds: 2\n')
            endpoint = f'http://127.0.0.1:{model.server_port}/v1'
            env = dict(HOME=d, HERMES_HOME=str(home), TMPDIR=d, TERM='xterm-256color', LANG='en_US.UTF-8',
                       PATH=str(Path(node).parent) + ':/usr/bin:/bin', NO_COLOR='1',
                       CUSTOM_BASE_URL=endpoint, OPENAI_BASE_URL=endpoint, OPENAI_API_KEY='sk-test-local')
            check_dashboard(env)
            check_ink(env, model)
        finally:
            model.shutdown()
