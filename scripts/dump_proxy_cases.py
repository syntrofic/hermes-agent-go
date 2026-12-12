"""Record upstream proxy Host/Origin and incremental SSE decisions without starting a server."""
import json
import os
from pathlib import Path
import sys
import tempfile
from unittest.mock import patch

sys.path.insert(0, str(Path(sys.argv[1]).resolve()))
with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, {"HOME": tmp, "HERMES_HOME": tmp + "/.hermes"}, clear=True):
    from hermes_cli.proxy.server import _LOOPBACK_HOSTS, _canonical_host, _is_wildcard, _local_request_error
    from hermes_cli.proxy.sse_done import SseDoneTracker

    hosts = []
    for bound in ["127.0.0.1", "0.0.0.0", "::1", "192.0.2.10"]:
        for host, origin, site in [
            ("localhost:8645", None, None),
            ("localhost:80", "http://localhost", "same-origin"),
            ("localhost.:8645", "http://localhost:8645", "none"),
            ("127.0.0.1:8645", "http://localhost:8645", None),
            ("[0:0::1]:8645", "http://[::1]:8645", None),
            ("192.0.2.10:8645", None, None),
            ("example.invalid:8645", None, None),
            ("example.invalid:8645", "http://example.invalid:8645", "same-origin"),
            ("example.invalid:8645", None, "same-origin"),
            ("localhost", "null", None),
            ("localhost", "https://localhost", None),
            ("localhost", None, "cross-site"),
            ("localhost", None, "same-site"),
            ("user@localhost:8645", None, None),
            ("localhost:65536", None, None),
            ("", None, None),
        ]:
            canonical = _canonical_host(bound.strip("[]"))
            reason = _local_request_error(host, origin, site, wildcard=_is_wildcard(canonical),
                                          allowed_hosts=_LOOPBACK_HOSTS | {canonical})
            hosts.append(dict(bound=bound, host=host, origin=origin, site=site, reason=reason or ""))

    finish = 'data: {"choices":[{"finish_reason":"stop"}]}\n\n'
    streams = []
    for raw in [
        "", "data: [DONE]\n\n", "data: {}\n\n", "data: [1,2]\n\n", finish, finish.rstrip(),
        finish + "data: [DONE]\n\n", finish + "data: {\n", finish + 'data: {"error":false}\n\n',
        ': ping\r\ndata: {"choices":[\r\ndata: {"finish_reason":"length"}]}\r\n\r\n',
        'data: {"choices":[{"finish_reason":"provider_error"}]}\n\n',
        'data: {"choices":[{"finish_reason":"ERROR"}]}\n\n',
        'data: {"choices":[{"finish_reason":null}]}\n\n',
        'data: {"lastOne":1}', 'data: {"lastOne":"true"}', 'data: {"lastOne":true}', 'data: {"lastOne":0}',
    ]:
        tracker = SseDoneTracker()
        for char in raw:
            tracker.feed(char.encode())
        streams.append(dict(data=raw, append=tracker.should_append_done()))
    print(json.dumps(dict(hosts=hosts, streams=streams), indent=2))
