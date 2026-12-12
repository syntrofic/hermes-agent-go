"""Record official resolve_ephemeral_system_prompt cases (v0.23.6)."""
import json, os, sys
sys.path.insert(0, os.environ["HERMES_SRC"])
from hermes_cli.personality import resolve_ephemeral_system_prompt

cases = [
    ("empty_cfg", {}),
    ("helpful", {"display": {"personality": "helpful"}}),
    ("none", {"display": {"personality": "none"}}),
    ("unknown_ignored", {"display": {"personality": "NOPE"}}),
    ("pirate", {"display": {"personality": "pirate"}}),
    ("manual_system_prompt", {"agent": {"system_prompt": "Manual overlay."}}),
    ("personality_beats_manual", {
        "display": {"personality": "helpful"},
        "agent": {"system_prompt": "Manual should lose."},
    }),
    ("manual_trim", {
        "display": {"personality": ""},
        "agent": {"system_prompt": " Manual trim. "},
    }),
    ("custom_structured", {
        "agent": {"personalities": {"custom": {"system_prompt": "CustomBot.", "description": "x"}}},
        "display": {"personality": "custom"},
    }),
    ("root_vs_agent_personalities", {
        "personalities": {"rooty": "Root prompt."},
        "agent": {"personalities": {"rooty": "Agent wins."}},
        "display": {"personality": "rooty"},
    }),
    ("tone_style_structured", {
        "agent": {"personalities": {"fancy": {
            "system_prompt": "Base line.",
            "tone": "warm",
            "style": "short",
            "description": "ignored in prompt",
        }}},
        "display": {"personality": "fancy"},
    }),
]
out = {"cases": [
    {"name": n, "cfg": cfg, "ephemeral": resolve_ephemeral_system_prompt(cfg)}
    for n, cfg in cases
]}
path = sys.argv[1]
os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
with open(path, "w", encoding="utf-8") as f:
    json.dump(out, f, ensure_ascii=False, indent=2)
    f.write("\n")
print("wrote", path, "cases", len(out["cases"]))
for c in out["cases"]:
    print(c["name"], "=>", repr(c["ephemeral"][:60]))
