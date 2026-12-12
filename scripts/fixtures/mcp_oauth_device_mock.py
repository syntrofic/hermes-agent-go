#!/usr/bin/env python3
"""Loopback MCP + RFC 8628 AS for local hermes mcp login --flow device recording.
Binds 127.0.0.1 only. Fake credentials use TESTONLY- prefix. Writes base URL to argv[1].
"""
from __future__ import annotations

import json
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT_FILE = sys.argv[1]
token_hits = 0
lock = threading.Lock()


class H(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def _json(self, status, payload):
        body = json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def _read(self):
        n = int(self.headers.get("Content-Length") or 0)
        return self.rfile.read(n) if n else b""

    @property
    def base(self):
        return f"http://127.0.0.1:{self.server.server_port}"

    def do_GET(self):
        if self.path.startswith("/.well-known/oauth-authorization-server"):
            return self._json(200, {
                "issuer": self.base,
                "device_authorization_endpoint": f"{self.base}/device",
                "token_endpoint": f"{self.base}/token",
                "registration_endpoint": f"{self.base}/register",
                "grant_types_supported": [
                    "urn:ietf:params:oauth:grant-type:device_code", "refresh_token"],
            })
        if self.path.startswith("/.well-known/oauth-protected-resource"):
            return self._json(200, {
                "resource": f"{self.base}/mcp",
                "authorization_servers": [self.base],
            })
        if self.path == "/mcp":
            self.send_response(401)
            self.send_header("WWW-Authenticate", 'Bearer realm="mcp"')
            self.end_headers()
            return
        self.send_response(404)
        self.end_headers()

    def do_POST(self):
        global token_hits
        body = self._read()
        if self.path == "/register":
            return self._json(201, {
                "client_id": "TESTONLY-client",
                "token_endpoint_auth_method": "none",
                "redirect_uris": ["http://127.0.0.1/callback"],
            })
        if self.path == "/device":
            return self._json(200, {
                "device_code": "TESTONLY-device",
                "user_code": "TEST-CODE",
                "verification_uri": f"{self.base}/verify",
                "interval": 0.05,
                "expires_in": 60,
            })
        if self.path == "/token":
            with lock:
                token_hits += 1
                n = token_hits
            if n == 1:
                return self._json(400, {"error": "authorization_pending"})
            return self._json(200, {
                "access_token": "TESTONLY-access",
                "refresh_token": "TESTONLY-refresh",
                "token_type": "Bearer",
                "expires_in": 3600,
            })
        if self.path == "/mcp":
            auth = self.headers.get("Authorization") or ""
            if not auth.startswith("Bearer TESTONLY-access"):
                self.send_response(401)
                self.end_headers()
                return
            try:
                req = json.loads(body.decode() or "{}")
            except ValueError:
                req = {}
            method = req.get("method")
            rid = req.get("id")
            if self.headers.get("Mcp-Session-Id") is None and method == "initialize":
                self.send_response(200)
                self.send_header("Mcp-Session-Id", "TESTONLY-sess")
                self.send_header("Content-Type", "application/json")
                payload = {
                    "jsonrpc": "2.0", "id": rid,
                    "result": {
                        "protocolVersion": "2025-03-26",
                        "capabilities": {"tools": {}},
                        "serverInfo": {"name": "oauth-fixture", "version": "0"},
                    },
                }
                raw = json.dumps(payload).encode()
                self.send_header("Content-Length", str(len(raw)))
                self.end_headers()
                self.wfile.write(raw)
                return
            if method == "notifications/initialized":
                self.send_response(202)
                self.end_headers()
                return
            if method == "tools/list":
                return self._json(200, {
                    "jsonrpc": "2.0", "id": rid,
                    "result": {"tools": [
                        {"name": "ping", "description": "ping",
                         "inputSchema": {"type": "object"}}]},
                })
            self.send_response(400)
            self.end_headers()
            return
        self.send_response(404)
        self.end_headers()


def main():
    srv = ThreadingHTTPServer(("127.0.0.1", 0), H)
    open(PORT_FILE, "w", encoding="utf-8").write(
        f"http://127.0.0.1:{srv.server_port}")
    srv.serve_forever()


if __name__ == "__main__":
    main()
