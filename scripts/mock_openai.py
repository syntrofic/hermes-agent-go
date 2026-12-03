#!/usr/bin/env python3
"""Minimal OpenAI-compatible mock. Records every request body to $MOCK_LOG (jsonl)."""
import json,os,sys,time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
LOG=os.environ.get("MOCK_LOG","/tmp/mock_requests.jsonl")
class H(BaseHTTPRequestHandler):
    def log_message(self,*a): pass
    def _send(self,code,obj):
        b=json.dumps(obj).encode(); self.send_response(code); self.send_header("Content-Type","application/json"); self.send_header("Content-Length",str(len(b))); self.end_headers(); self.wfile.write(b)
    def do_GET(self):
        open(LOG,"a").write(json.dumps({"method":"GET","path":self.path})+"\n")
        if self.path.endswith("/models"): return self._send(200,{"object":"list","data":[{"id":"mock-model","object":"model"}]})
        self._send(404,{"error":"nf"})
    def do_POST(self):
        n=int(self.headers.get("Content-Length",0)); body=self.rfile.read(n)
        try: j=json.loads(body)
        except Exception: j=None
        hdrs={k:v for k,v in self.headers.items() if k.lower() not in("authorization",)}
        open(LOG,"a").write(json.dumps({"method":"POST","path":self.path,"headers":hdrs,"body":j})+"\n")
        if self.path.endswith("/chat/completions"):
            stream=j and j.get("stream")
            msg={"role":"assistant","content":"MOCK_REPLY"}
            if stream:
                self.send_response(200); self.send_header("Content-Type","text/event-stream"); self.end_headers()
                for ch in [{"choices":[{"index":0,"delta":{"role":"assistant","content":"MOCK_"}}]},{"choices":[{"index":0,"delta":{"content":"REPLY"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}]:
                    ch.update(id="c1",object="chat.completion.chunk",created=int(time.time()),model="mock-model")
                    self.wfile.write(("data: "+json.dumps(ch)+"\n\n").encode()); self.wfile.flush()
                self.wfile.write(b"data: [DONE]\n\n"); return
            return self._send(200,{"id":"c1","object":"chat.completion","created":int(time.time()),"model":"mock-model","choices":[{"index":0,"message":msg,"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}})
        self._send(404,{"error":"nf"})
ThreadingHTTPServer(("127.0.0.1",int(sys.argv[1]) if len(sys.argv)>1 else 18080),H).serve_forever()
