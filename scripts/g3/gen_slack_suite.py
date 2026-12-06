#!/usr/bin/env python3
"""Generate scripts/oracle_suites/slack.json (lane 06)."""
import json, os
LONG = "L" * 175
cases = []
def case(name, steps, files=None, watch=(), stderr=True):
    cases.append({"name": name, "files": files or {}, "stderr": stderr, "watch": list(watch),
                  "steps": [{"argv": s} if isinstance(s, list) else s for s in steps]})
case("bare", [["slack"]])
case("manifest_default", [["slack", "manifest"]])
case("manifest_slashes_only", [["slack", "manifest", "--slashes-only"]])
case("manifest_no_assistant", [["slack", "manifest", "--no-assistant", "--name", "N" * 40, "--description", "D" * 150]])
case("manifest_agent_view", [["slack", "manifest", "--agent-view", "--long-description", LONG + "é"]])
case("manifest_gates_on", [["slack", "manifest", "--slashes-only"]],
     files={"config.yaml": "display:\n  tool_progress_command: true\nskills:\n  write_approval: 'yes'\n"})
case("manifest_gates_off_str", [["slack", "manifest", "--slashes-only"]],
     files={"config.yaml": "display:\n  tool_progress_command: 'false'\nskills:\n  write_approval: 0\n"})
case("long_desc_short", [["slack", "manifest", "--long-description", "short"]])
case("long_desc_long", [["slack", "manifest", "--long-description", "x" * 4001]])
case("long_desc_slashes", [["slack", "manifest", "--slashes-only", "--long-description", LONG]])
case("long_desc_file", [["slack", "manifest", "--long-description-file", "<TMP>/u/.hermes/ld.txt", "--no-assistant"]],
     files={"ld.txt": "\ufeff" + "F" * 200 + "\r\n"})
case("long_desc_file_missing", [["slack", "manifest", "--long-description-file", "<TMP>/nope.txt"]])
case("write_default", [["slack", "manifest", "--write"]], watch=["slack-manifest.json"])
case("write_path", [["slack", "manifest", "--write", "<TMP>/u/.hermes/out/dir/m.json", "--slashes-only"]], watch=["out/dir/m.json"])
case("mutex", [["slack", "manifest", "--agent-view", "--no-assistant"]])
out = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "oracle_suites", "slack.json")
json.dump({"cases": cases}, open(out, "w"), indent=1)
print(len(cases), "cases ->", out)
