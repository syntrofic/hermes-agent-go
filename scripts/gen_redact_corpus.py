#!/usr/bin/env python3
"""Build testdata/golden/redact_corpus.json.gz from official v0.23.6 redact_sensitive_text.

Inputs: every distinct text the official redaction tests fed to redact_sensitive_text, captured
with scripts/redact_capture_plugin.py (JSONL). Each text is re-run in this clean process (empty
vault/secret-source registries, throwaway HERMES_HOME) under six flag sets and three wrappers. The file is gzip so the
official tests' fake credential shapes are not plain text in the repo.
Usage: HERMES_HOME=<tmp> HOME=<tmp> oracle/venv/bin/python scripts/gen_redact_corpus.py <src-hermes> <cap.jsonl> <out.json.gz>
"""
import gzip, json, sys
SRC, CAP, OUT = sys.argv[1:4]
sys.path.insert(0, SRC)
from agent.redact import redact_sensitive_text as r, redact_code_output, redact_for_egress, redact_derived_text
MODES = {
    "N": {},
    "F": {"force": True},
    "U": {"force": True, "redact_url_credentials": True},
    "C": {"force": True, "code_file": True},
    "R": {"force": True, "file_read": True},
    "S": {"force": True, "file_read": True, "secret_file": True},
}
# Wrappers: O = redact_code_output(force=True), E = redact_for_egress(), D = redact_derived_text().
EXTRA = {
    "O": lambda t: redact_code_output(t, force=True),
    "E": lambda t: redact_for_egress(t),
    "D": redact_derived_text,
}
MAX = 20000
texts = [json.loads(line)["text"] for line in open(CAP)]
# Deterministic variants of the texts the official redactor changes: JSON-encoded, joined,
# ANSI/control-split, case-flipped, line-numbered and spaced forms stress the same passes.
import random
rnd = random.Random(0)
hits = [t for t in texts if len(t) < 2000 and r(t, force=True) != t]
def _variants(t):
    yield json.dumps(t)
    yield json.dumps({"output": t})
    yield t + "\n" + rnd.choice(hits)
    i = rnd.randrange(len(t) + 1)
    yield t[:i] + rnd.choice(["\x1b[31m", "\u200b", "\n", "\r\n", "\t", " "]) + t[i:]
    yield t.swapcase()
    yield "\n".join(f"{n + 1}|{ln}" for n, ln in enumerate(t.split("\n")))
    yield t.replace("=", " = ").replace(": ", ":")
for t in list(hits):
    texts.extend(_variants(t))
rows, seen = [], set()
for t in texts:
    if len(t) > MAX or t in seen:
        continue
    seen.add(t)
    try:
        t.encode("utf-8")
    except UnicodeEncodeError:
        continue  # lone surrogates: Go strings cannot carry them
    out = {"F": r(t, **MODES["F"])}
    for k, kw in MODES.items():
        if k != "F":
            v = r(t, **kw)
            if v != out["F"]:
                out[k] = v
    for k, fn in EXTRA.items():
        v = fn(t)
        if v != out["F"]:
            out[k] = v
    rows.append({"t": t, "o": out})
with gzip.open(OUT, "wt", encoding="utf-8") as f:
    json.dump(rows, f, ensure_ascii=False, separators=(",", ":"))
print(len(rows), "texts")
