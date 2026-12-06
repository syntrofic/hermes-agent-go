#!/usr/bin/env python3
"""Record official v0.23.6 MCP wire-body cap behavior (tools.mcp.errors._make_mcp_body_cap_transport)
over chunked bodies for internal/httpx. Usage: oracle/venv/bin/python scripts/oracle_httpx_cap.py <src-hermes> <out.json>"""
import asyncio, json, sys
sys.path.insert(0, sys.argv[1])
import httpx
from tools.mcp.errors import _make_mcp_body_cap_transport

URL = "http://mcp.test/stream"
S = "text/event-stream"
cases = [
    ("finite_under", "application/json", None, 10, ["12345", "678"]),
    ("finite_exact", "application/json", None, 8, ["1234", "5678"]),
    ("finite_over", "application/json", None, 8, ["1234", "56789"]),
    ("declared_over", "application/json", "11", 10, ["0123456789A"]),
    ("declared_bad", "application/json", "abc", 5, ["123"]),
    ("sse_events_reset", S, None, 12, ["data: aaaa\n\n", "data: bbbb\n\n", "data: cccc\n\n"]),
    ("sse_event_over", S, None, 12, ["data: aaaaaaaaaaaa\n\n"]),
    ("sse_split_boundary", S, None, 12, ["data: aaaa\n", "\ndata: bb", "bb\n\n"]),
    ("sse_crlf", S, None, 14, ["data: aaaa\r\n\r\n", "data: bbbb\r\n\r\n"]),
    ("sse_cr_only", S, None, 12, ["data: aaaa\r\r", "data: bbbb\r\r"]),
    ("sse_crlf_not_boundary", S, None, 10, ["data: a\r\ndata: b\r\n"]),
    ("sse_mixed", S, None, 12, ["data: aa\n\r", "data: bb\r\n\n"]),
    ("sse_long_partial", S, None, 10, ["data: 1234", "5"]),
    ("sse_keepalives", S, None, 6, [":k\n\n"] * 20),
    ("sse_tail_straddle", S, None, 9, ["data: x\r", "\n", "\r\ndata: y\n\n"]),
]

async def run(ct, cl, limit, chunks):
    class Body(httpx.AsyncByteStream):
        async def __aiter__(self):
            for c in chunks:
                yield c.encode()
    def handler(request):
        headers = {"content-type": ct}
        if cl is not None:
            headers["content-length"] = cl
        return httpx.Response(200, headers=headers, stream=Body())
    tr = _make_mcp_body_cap_transport(httpx, httpx.MockTransport(handler), limit)
    got = b""
    try:
        async with httpx.AsyncClient(transport=tr) as c:
            async with c.stream("GET", URL) as r:
                async for b in r.aiter_raw():
                    got += b
        return {"body": got.decode(), "error": None}
    except httpx.ReadError as e:
        return {"body": got.decode(), "error": str(e)}

out = []
for name, ct, cl, limit, chunks in cases:
    r = asyncio.run(run(ct, cl, limit, chunks))
    out.append({"name": name, "content_type": ct, "content_length": cl, "limit": limit, "chunks": chunks, **r})
json.dump(out, open(sys.argv[2], "w"), indent=1)
open(sys.argv[2], "a").write("\n")
