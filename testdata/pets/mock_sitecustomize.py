# Loaded by the official CLI through PYTHONPATH=u/.hermes/mock (scripts/oracle_suites/pets_net.json).
# Replaces the network under utils.url_safety with an in-process httpx.MockTransport that serves
# $HERMES_HOME/mock/routes.json, and resolves the mock hosts to a public address so the official
# is_safe_url check runs unchanged. The Go replay serves the same routes from a 127.0.0.1 TLS server.
import json
import os

_HH = os.environ.get("HERMES_HOME", "")
_ROUTES_PATH = os.path.join(_HH, "mock", "routes.json")


def _response(request):
    import httpx
    routes = json.load(open(_ROUTES_PATH, encoding="utf-8"))
    if request.headers.get("user-agent") != "hermes-agent-petdex":
        return httpx.Response(400, request=request, content=b"bad user agent")
    r = routes["urls"].get(str(request.url))
    if r is None:
        return httpx.Response(404, request=request)
    if "file" in r:
        body = open(os.path.join(_HH, "mock", r["file"]), "rb").read()
    elif "json" in r:
        body = json.dumps(r["json"]).encode()
    else:
        body = r.get("text", "").encode()
    return httpx.Response(r.get("status", 200), headers=r.get("headers", {}), content=body, request=request)


def _install():
    import socket
    import httpx
    import utils.url_safety as us
    hosts = set(json.load(open(_ROUTES_PATH, encoding="utf-8"))["hosts"])

    def getaddrinfo(hostname, port=None):
        if hostname in hosts:
            return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("93.184.216.34", port or 0))]
        raise socket.gaierror(-2, "Name or service not known")

    us._getaddrinfo = getaddrinfo
    us.create_ssrf_safe_client = lambda **kw: httpx.Client(transport=httpx.MockTransport(_response), **kw)


if os.path.isfile(_ROUTES_PATH):
    _install()
