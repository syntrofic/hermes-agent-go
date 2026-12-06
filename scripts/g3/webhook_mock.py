#!/usr/bin/env python3
"""Loopback mock webhook receiver for oracle cases (lane 06). Fake secrets only.

usage: webhook_mock.py <secret> <config.yaml path> [status]
Binds 127.0.0.1:0, writes a config.yaml enabling the webhook platform on that port (host
"localhost"), forks, and serves ONE POST: it verifies the request the way the gateway's webhook
adapter would (generic V2 timestamp HMAC, GitHub, GitLab, Linear) and answers with a JSON summary.
"""
import hashlib, hmac, json, os, socket, sys
from http.server import BaseHTTPRequestHandler, HTTPServer

secret, cfg = sys.argv[1], sys.argv[2]
status = int(sys.argv[3]) if len(sys.argv) > 3 else 202

class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length") or 0))
        h = self.headers
        mac = lambda m: hmac.new(secret.encode(), m, hashlib.sha256).hexdigest()
        scheme = "none"
        if h.get("X-Webhook-Signature-V2"):
            ok = hmac.compare_digest(h["X-Webhook-Signature-V2"], mac(h.get("X-Webhook-Timestamp", "").encode() + b"." + body))
            scheme = "generic-v2" if ok else "generic-v2-BAD"
        elif h.get("X-Hub-Signature-256"):
            scheme = "github" if h["X-Hub-Signature-256"] == "sha256=" + mac(body) else "github-BAD"
        elif h.get("Linear-Signature"):
            scheme = "linear" if h["Linear-Signature"] == mac(body) else "linear-BAD"
        elif h.get("X-Gitlab-Token"):
            scheme = "gitlab" if h["X-Gitlab-Token"] == secret else "gitlab-BAD"
        try:
            payload = json.loads(body)
        except ValueError:
            payload = None
        out = json.dumps({"path": self.path, "scheme": scheme, "content_type": h.get("Content-Type"),
                          "event": h.get("X-GitHub-Event") or h.get("X-Gitlab-Event"), "payload": payload}, sort_keys=True)
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out.encode())

srv = HTTPServer(("127.0.0.1", 0), H)
port = srv.server_address[1]
extra = open(cfg).read() if os.path.exists(cfg) else ""
with open(cfg, "w") as f:
    f.write(extra + "platforms:\n  webhook:\n    enabled: true\n    extra:\n      host: localhost\n      port: %d\n" % port)
if os.fork():
    os._exit(0)
os.setsid()
srv.timeout = 60
srv.handle_request()
