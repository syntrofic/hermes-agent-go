#!/usr/bin/env python3
"""Dump official iron-proxy proxy.yaml / mappings.json bytes for fixed inputs (egress parity).

Usage: oracle/venv/bin/python scripts/dump_egress_config.py <src-hermes> <out.json>
"""
import json, os, sys, tempfile
sys.path.insert(0, sys.argv[1])
from pathlib import Path

out = []
with tempfile.TemporaryDirectory() as tmp:
    os.environ["HERMES_HOME"] = tmp
    from agent.proxy_sources import iron_proxy as ip
    M = ip.TokenMapping
    cases = [
        ("bearer_and_header", [M("openai-" + "a" * 32, "OPENAI_API_KEY", ("api.openai.com",)),
                               M("anthropic-" + "b" * 32, "ANTHROPIC_API_KEY", ("api.anthropic.com",), ("x-api-key", "Authorization")),
                               M("gemini-" + "c" * 32, "GEMINI_API_KEY", ("generativelanguage.googleapis.com",), ("x-goog-api-key",), ("GOOGLE_API_KEY",))],
         dict(tunnel_port=47911, allowed_hosts=None, upstream_deny_cidrs=None, http_listen=["127.0.0.1:47911"])),
        ("extra_hosts_custom_deny", [M("openrouter-" + "d" * 32, "OPENROUTER_API_KEY", ("openrouter.ai", "*.openrouter.ai")),
                                     M("azure_openai-" + "e" * 32, "AZURE_OPENAI_API_KEY", ("*.openai.azure.com", "*.cognitiveservices.azure.com", "*.services.ai.azure.com"), ("api-key", "Authorization"))],
         dict(tunnel_port=9090, allowed_hosts=list(ip._DEFAULT_ALLOWED_HOSTS) + ["example.com", "corp.example.org"], upstream_deny_cidrs=[], http_listen=["bridge.invalid:9090"])),
        ("no_mappings", [], dict(tunnel_port=1, allowed_hosts=None, upstream_deny_cidrs=["fd00::/8"], http_listen=["127.0.0.1:1"])),
    ]
    for name, mappings, kw in cases:
        cfg = ip.build_proxy_config(mappings=mappings, ca_cert=Path("/H/proxy/ca.crt"), ca_key=Path("/H/proxy/ca.key"),
                                    audit_log=Path("/H/proxy/audit.log"), **kw)
        yp = ip.write_proxy_config(cfg)
        mp = ip.write_mappings(mappings)
        loaded = [[m.proxy_token, m.real_env_name, list(m.upstream_hosts), list(m.match_headers), list(m.alias_env_names)] for m in ip.load_mappings()]
        out.append({"name": name, "mappings": [[m.proxy_token, m.real_env_name, list(m.upstream_hosts), list(m.match_headers), list(m.alias_env_names)] for m in mappings],
                    "kw": kw, "proxy_yaml": yp.read_text(), "mappings_json": mp.read_text(), "loaded": loaded})
    env = {"OPENAI_API_KEY": "x", "GOOGLE_API_KEY": "y", "AWS_SECRET_ACCESS_KEY": "z", "XAI_API_KEY": "", "NOUS_API_KEY": "n"}
    os.environ.clear(); os.environ.update(env)
    disc = [[m.real_env_name, list(m.upstream_hosts), list(m.match_headers), list(m.alias_env_names), m.proxy_token.rsplit("-", 1)[0]] for m in ip.discover_provider_mappings()]
    out.append({"name": "discover", "env": env, "discovered": disc, "uncovered": ip.discover_uncovered_providers()})
json.dump(out, open(sys.argv[2], "w"), indent=1)
print(len(out), "cases ->", sys.argv[2])
