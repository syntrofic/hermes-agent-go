#!/usr/bin/env python3
"""Generate docs/REMAINING.md from the Go CLI inventory + upstream v0.23.6 tree.

Inputs: inventory TSV (go test ./internal/cli -run TestRemainingInventory with
HERMES_INVENTORY_OUT set) and the upstream checkout path. Pure stdlib; not used by go test.
"""
import glob, os, sys, re, json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

inv, up, out = sys.argv[1], sys.argv[2], sys.argv[3]
rows = [l.rstrip("\n").split("\t") for l in open(inv) if l.strip()]
missing = [p for s, p in rows if s == "MISSING"]
done = [p for s, p in rows if s == "handler"]
if not rows or len(done) + len(missing) != len(rows) or len(set(done + missing)) != len(rows):
    raise SystemExit("Invalid or duplicate CLI inventory")
def golden(name, expected):
    data = json.loads((ROOT / "testdata" / "golden" / (name + ".json")).read_text())
    if len(data) != expected:
        raise SystemExit(f"Unexpected v0.23.6 {name} size: {len(data)}")
    return data


GROUPS = [
 ("G1", "Local state and config (needs: atomic config/file write, state.db writer, profile dirs)",
  ["sessions","memory","profile","model","tools","fallback","moa","skin","usage","prompt-size","dump",
   "checkpoints","worktree","journey","project","backup","import","debug","cron","kanban","bundles",
   "approvals","security","verify","vault","secrets","pause","resume","clipboard"]),
 ("G2", "Extensions (needs: G1 + subprocess + git + HTTP client)",
  ["skills","plugins","hooks","mcp","curator","lsp","pets","computer-use","connectors"]),
 ("G3", "Network, gateway, messaging, OAuth (needs: G1/G2 + HTTP server/client, platform adapters, mock endpoints)",
  ["gateway","webhook","send","pairing","peer","whatsapp","whatsapp-cloud","slack","auth","login","logout",
   "portal","egress","proxy","monitoring","dashboard","webapp","desktop","console","browser"]),
 ("G6", "Lifecycle (needs: everything above)",
  ["update","uninstall","setup","doctor","migrate","codex-runtime"]),
]
PARTIAL_FLAGS = ["sessions export --format html", "sessions export --format trace",
    "insights (non-empty)", "logs -f", "cron resume --at", "cron resume --run-now", "status --deep",
    "gateway status --deep", "gateway status --full", "gateway status --system", "acp --setup", "acp --setup-browser", "profile describe --auto",
    "profile export (full force-redaction pipeline)"]
# Not a CLI flag; tracks the temporary local catalog behind session/set_model (lane 07).
PARTIAL_NOTES = [
    "vault external password manager sessions and live browser fill",
    "vault migration on physical OS keychains",
    "monitoring health and diagnostic telemetry delivery",
    "session correction queues, live context accounting and compaction",
    "send attachments and providers outside the implemented text transports",
    "WhatsApp pairing against a real Node bridge",
    "backup plugin-defined memory paths and gateway service restart",
    "acp session/set_model live model catalog",
    "kanban cross-process worker client and profile owner IPC",
    "kanban goal-mode judge and automatic worker lifecycle hooks",
    "kanban artifact discovery from completion prose",
    "cron remote platform delivery and gateway execution",
    "oneshot explicit toolsets beyond Kanban, project and MCP",
    "model picker online discovery, login and curses interface",
    "auth lifecycle for plugin providers and remote disconnect",
    "fallback diagnostics for special provider transports",
    "project workspace changes from a live desktop chat",
    "project creation telemetry when opted in",
    "replay of multipart history in resumed sessions",
    "setup online discovery, platform services and external migrations",
    "doctor external dependency and browser probes",
    "gateway messaging platform connections, delivery and scheduling",
    "gateway durable owner restart, session recovery and cross-client routing",
    "oneshot Anthropic OAuth transport",
    "web search, extraction, vision and browser live backends",
    "unported slash command branches in the interactive REPL",
    "dashboard login, profile registration and full HTTP router coverage",
    "TUI plugin commands and dynamic argument completions",
    "gateway serving more than one profile, profile administration tickets and HTTP writes",
    "plugins interactive selector, settings editor and dependency installation",
]
def group_of(top):
    for g, _, tops in GROUPS:
        if top in tops: return g
    return "G1"

def official(top):
    t = top.replace("-", "_")
    c = [f"hermes_cli/subcommands/{t}.py", f"hermes_cli/{t}_cmd.py", f"hermes_cli/{t}.py"]
    if top == "project": c.extend(["hermes_cli/projects_cmd.py", "hermes_cli/projects_db.py"])
    found = [x for x in c if os.path.exists(os.path.join(up, x))]
    return ", ".join(f"`{x}`" for x in found) or "`hermes_cli/_parser.py`"

def tests(top):
    t = top.replace("-", "_")
    fs = sorted(glob.glob(os.path.join(up, "tests/hermes_cli", f"test_{t}*.py")))
    if not fs: return "—"
    names = [os.path.basename(f) for f in fs]
    s = ", ".join(f"`{n}`" for n in names[:4])
    return s + (f" (+{len(names)-4})" if len(names) > 4 else "")

done_ev = {}
_df = os.path.join(os.path.dirname(os.path.abspath(__file__)), "remaining_done.tsv")
if os.path.exists(_df):
    for line in open(_df):
        if line.strip():
            k, _, ev = line.rstrip("\n").partition("\t")
            if not ev or k in done_ev or k in missing:
                raise SystemExit(f"Invalid, duplicate or stale evidence: {k}")
            done_ev[k] = ev
by = {}
for p in list(missing) + [d for d in done_ev if d in done]:
    top = p.split()[0]
    by.setdefault(group_of(top), {}).setdefault(top, []).append(p)

L = []
w = L.append
w("# REMAINING — work left for a full v0.23.6 replacement\n")
w("Generated by `scripts/gen_remaining.py` from the Go CLI tree (`TestRemainingInventory`) and the upstream checkout.")
w("`TestRemainingListsEveryUnimplementedCLIPath` fails if a CLI path that still exits 70 is missing here.\n")
w("Upstream size for scale: hermes_cli ≈348k lines, agent ≈178k, gateway ≈150k, tools ≈83k, plugins ≈83k, ui-tui ≈93k, tui_gateway ≈52k, about 9,000 pytest files. Go progress is measured by the checks below.\n")
w("@@COUNTS@@")
w("An open item may be absent, partial, or awaiting verification. A check records a tested behavior, and other branches can still be pending. See [the file inventory](UPSTREAM_SCOPE.md) for the complete source tree.\n")
w("## G0 — Infrastructure (do first)\n")
w("### Infrastructure items\n")
for item in [
 ("Subprocess runner with timeout, env scrub, process-group kill", "tools/environments/local.py, hermes_cli/_subprocess_compat.py", "done (D-01-012, terminal/execute_code/process_manage → `internal/proc` Run/Start/KillTree + BuildSubprocessEnv)", "tests/tools/test_terminal*.py"),
 ("terminal `pty=true`, timeout promotion to background, detached background", "tools/terminal_tool.py", "done (TestTerminalBackgroundMatchesOfficial, TestTerminalBackgroundPromotionRunsOnce, TestTerminalPTYInteract)", "tests/tools/test_terminal*.py"),
 ("process_manage leftover actions (write/submit/close/…)", "tools/process_registry.py", "done (TestProcessPipeStdinAndWait, TestProcessLogsAndReceipts, TestProcessHandoffOwnership)", "tests/tools/test_process*.py"),
 ("V4A `patch` mode", "tools/patch_parser.py", "done (D-01-018, `parseV4APatch` + `applyV4APatch` wired in `Patch`; local FS validate/apply)", "tests/tools/test_patch*.py"),
 ("HTTP client with configurable endpoint and mock-server tests", "agent/*, tools/web_tools.py", "provider clients exist; web/vision use mock backends", "tests/tools/test_web*.py"),
 ("Agent loop and model call: chat_completions", "run_agent.py, agent/", "done for oneshot and sequential tool loop (P4)", "tests/agent/*"),
 ("Agent loop: other api_modes (codex_responses, bedrock, …)", "agent/transports/*", "done (D-01-013/022/023: chat/anthropic/codex_responses/gemini + bedrock_converse Mantle+Converse bearer HTTP; Converse SigV4; aux CallWithRecovery)", "tests/agent/test_*transport*.py"),
 ("OAuth credential sources (anthropic OAuth, codex, nous, qwen, xai, minimax)", "hermes_cli/auth*.py", "done (D-01-015/016/021/024, resolve+refresh + LoginXAI/Nous/Minimax/Codex/Qwen/Anthropic/OpenRouter PKCE against httpxtest)", "tests/hermes_cli/test_auth*.py"),
 ("MCP HTTP/SSE transport", "tools/mcp_tool.py", "done (D-01-011, `internal/mcp/http.go` ConnectHTTP: Streamable HTTP then SSE; Discover dials HTTP; `TestConnectHTTPStreamableEcho`/`TestConnectHTTPFallsBackToSSE`)", "tests/tools/test_mcp*.py"),
 ("delegate_task spawn of a subagent", "tools/delegate_tool.py", "done (D-01-019, `DelegateTask` joins children via injectable `SubagentRunner` / `agent.MakeSubagentRunner`; background dispatch deferred)", "tests/tools/test_delegate*.py"),
 ("tool_call bridge (`internal/tools/toolcall.go:180`)", "tools/tool_call_tool.py", "done (MCP, plugin and connector hosts, deferred process_manage via tool_search and tool_call)", "tests/tools/test_tool_call*.py"),
 ("Plugin-qualified skills `plugin:skill`", "tools/skills_tool.py", "done (TestPluginSkillsOfficial, TestPluginSkillsBoundaries)", "tests/tools/test_skill*.py"),
 ("Cron tick execution (fire jobs, advance schedule)", "cron/scheduler.py", "done (D-01-014, TickExec: advance_next_runs before fire, claim/mark, output under cron/output/, WithJobsLock; Tick remains scan-only)", "tests/cron/*"),
 ("Home bootstrap `ensure_hermes_home` (subdirs 0700 + SOUL.md seed)", "hermes_cli/config.py", "done (D288, `internal/home/ensure.go`; legacy-template SOUL.md upgrade not ported)", "tests/hermes_cli/test_config*.py"),
 ("`save_config` default stripping + `_config_version` stamp", "hermes_cli/config.py", "done (D288/D291 full-tree save; D294 ruamel 2/4/2 re-indent, comment columns, number re-emission; YAML 1.1 non-string keys still a gap)", "tests/hermes_cli/test_config*.py"),
 ("Toolset resolution `_get_platform_tools` (needed by tools list/enable/disable, memory status)", "hermes_cli/tools_config.py, tools/toolsets.py", "done (D294, `internal/toolsets`; tables dumped by scripts/dump_toolsets.py; bundled a2a plugin toolset only, xAI OAuth probe not ported)", "tests/hermes_cli/test_tools_config*.py"),
 ("Non-loopback serve bind", "hermes_cli/serve*.py", "done (D-01-017, `ShouldRequireAuth` + Listen refuses non-loopback without auth providers; default host 127.0.0.1; tests bind loopback only)", "tests/hermes_cli/test_serve*.py"),
]:
    mark = "x" if item[2].startswith("done") else " "
    w(f"- [{mark}] **{item[0]}** — official: `{item[1]}`; Go: {item[2]}; verify: `{item[3]}`")
w("")
w("### Official registry tools")
w("Official: `tools/*.py`. Verify: `tests/tools/`.\n")
_done_tools = {
    "clarify", "close_terminal", "focus_pane", "read_terminal", "read_window_below", "todo_list",
    "session_search", "set_theme", "image_generate", "text_to_speech", "video_analyze", "video_generate",
    "terminal", "process_manage", "read_file", "search_files", "write_file", "patch", "execute_code",
    "memory", "skills_list", "skill_view", "skill_manage", "delegate_task",
}
registry = golden("tools_registry", 60)
if _done_tools - registry.keys():
    raise SystemExit("Stale tool names")
for tname in sorted(registry):
    mark = "x" if tname in _done_tools or f"tool {tname}" in done_ev else " "
    proof = done_ev.get(f"tool {tname}")
    w(f"- [{mark}] tool `{tname}`" + (f" — {proof}" if proof else ""))
w("")
order = ["G1", "G2", "G3", "G6"]
for g, desc, _ in GROUPS:
    w(f"## {g} — {desc}\n")
    for top in sorted(by.get(g, {})):
        paths = by[g][top]
        left = [p for p in paths if p not in done_ev]
        w(f"### `hermes {top}` ({len(left)} left of {len(paths)})")
        w(f"Official: {official(top)}. Verify: {tests(top)}. Go: paths without a handler exit 70 via `internal/cli/run.go` notImplemented.\n")
        for p in paths:
            if p in done_ev:
                w(f"- [x] `hermes {p}` — {done_ev[p]}")
            else:
                w(f"- [ ] `hermes {p}`")
        w("")
    if g == "G1":
        w("### Modes and flags on registered handlers")
        w("The named mode is tracked separately from its command.\n")
        for pf in PARTIAL_FLAGS:
            key = f"partial {pf}" if not pf.startswith("partial ") else pf
            # remaining_done.tsv keys match the checkbox body after the mark:
            # "partial `hermes acp --setup`" uses key "acp --setup" via PARTIAL_FLAGS
            # plus prefix "partial hermes " in REMAINING; accept "acp --setup" or "partial hermes acp --setup".
            ev = done_ev.get(key) or done_ev.get(f"partial hermes {pf}") or done_ev.get(pf)
            if ev:
                w(f"- [x] partial `hermes {pf}` — {ev}")
            else:
                w(f"- [ ] partial `hermes {pf}`")
        for note in PARTIAL_NOTES:
            ev = done_ev.get(note) or done_ev.get(f"partial {note}")
            if ev:
                w(f"- [x] partial `{note}` — {ev}")
            else:
                w(f"- [ ] partial `{note}`")
        w("")
w("## G4 — ACP and TUI gateway JSON-RPC\n")
w("### ACP methods")
w("Official: `acp_adapter/server.py`, `acp_adapter/session.py`. Verify: `tests/acp_adapter/`. Needs the G0 agent loop.\n")
for m in ["session/prompt", "session/resume", "session/fork", "authenticate", "session/cancel", "session/set_mode", "session/set_model"]:
    key = f"acp {m}"
    if key in done_ev:
        w(f"- [x] acp `{m}` — {done_ev[key]}")
    else:
        w(f"- [ ] acp `{m}`")
w("")
# Some RPCs are registered by decorators or generated from family tables. The
# official shared client contract covers those methods as well as @method.
rpc = json.loads((Path(up) / "apps/shared/src/gateway-contract.openrpc.json").read_text())
names = [entry["name"] for entry in rpc["methods"]]
srcm = set(names)
contracts = json.loads((ROOT / "internal/tuigateway/contracts/params.json").read_text())["methods"]
if len(names) != 265 or len(srcm) != len(names) or srcm != set(contracts):
    raise SystemExit(f"Unexpected v0.23.6 TUI contracts ({len(names)} methods, diff {srcm ^ set(contracts)})")
for key in done_ev:
    if key.startswith("tui ") and key[4:] not in srcm:
        raise SystemExit(f"Unknown TUI method: {key}")
have = {"ping","gateway.capabilities","client.capabilities","client.activity","gateway.ping"}
rest = sorted(srcm)
w(f"### TUI gateway methods")
w("The official `apps/shared/src/gateway-contract.openrpc.json` lists all 265 methods including dynamically registered families. Verify: `tests/tui_gateway/`. Go: `internal/tuigateway/methods_*.go` registered via `Register` (D-08-001).\n")
for m in rest:
    if m in have:
        w(f"- [x] tui `{m}` — handshake")
    elif f"tui {m}" in done_ev:
        w(f"- [x] tui `{m}` — {done_ev[f'tui {m}']}")
    else:
        w(f"- [ ] tui `{m}`")
w("")
# Owner methods include overrides of the same name with a different wire contract.
owner = json.loads((ROOT / "internal/tuigateway/contracts/owner.json").read_text())
for section, count, label, heading in [
        ("x-canonical-methods", 56, "owner", "Authenticated gateway methods"),
        ("x-canonical-namespaces", 1, "namespace", "Plugin RPC namespaces"),
        ("x-server-requests", 16, "request", "Server-to-client requests"),
        ("x-notifications", 80, "event", "Gateway event payloads")]:
    entries = sorted(x["name"] for x in rpc[section])
    if len(entries) != count or entries != sorted(owner[section]):
        raise SystemExit(f"Unexpected pinned gateway catalog {section}")
    w(f"### {heading}")
    w("These entries have separate contracts in the upstream OpenRPC specification. A legacy method with the same name does not establish coverage.\n")
    for k in done_ev:
        if k.startswith(label + " ") and k.split(" ", 1)[1] not in entries:
            raise SystemExit(f"Unknown {label} contract: {k}")
    for m in entries:
        evidence = done_ev.get(f"{label} {m}")
        w(f"- [x] {label} `{m}` — {evidence}" if evidence else f"- [ ] {label} `{m}`")
    w("")
w("## G5 — TUI, slash commands, themes, browser\n")
w("### Full TUI\n")
w("- [ ] Full TUI (official `ui-tui/` Ink app ≈93k lines plus `cli.py` prompt_toolkit REPL). The pinned official Ink client builds and the Go gateway launch path exists. Classic chat has a Go runtime. Screen-for-screen PTY parity and remaining owner RPCs are still unproven.")
w("")
w("### Slash commands")
w("Official: `hermes_cli/commands.py`, `cli_commands_*.py`. Verify: `tests/hermes_cli/test_slash*.py`, `tests/hermes_cli/test_cli*.py`. Go: `internal/slash/dispatch.go`.\n")
# Pre-existing CLI commands were omitted from the original incremental list.
baseline = set("""help quit version profile whoami yolo compress title tools toolsets model memory skills
status config history new clear resume context usage verbose timestamps footer save retry undo stop agents
queue steer copy insights debug approvals bg btw reasoning backup voice plugins""".split())
for cmd in golden("slash_commands", 90):
    c = cmd["name"]
    if f"slash /{c}" in done_ev:
        w(f"- [x] slash `/{c}` — {done_ev[f'slash /{c}']}")
    elif c in baseline:
        w(f"- [x] slash `/{c}` — CLI behavior in `internal/slash`; see partials below")
    elif cmd["gateway_only"]:
        w(f"- [ ] slash `/{c}` — gateway only")
    else:
        w(f"- [ ] slash `/{c}`")
w("")
# G5 slash partials: command is ticked but a named branch still waits on the Full TUI / another lane.
g5_partials = [
    ("slash /redraw (Env.Redraw / actual UI repaint)", "slash /redraw (Env.Redraw / actual UI repaint)"),
]
open_g5p = [label for key, label in g5_partials if key not in done_ev]
w(f"### Slash command partials ({len(open_g5p)} left of {len(g5_partials)})")
w("Go: the slash handler is registered and typography matches; the named branch still waits on the Full TUI REPL or another lane.\n")
for key, label in g5_partials:
    if key in done_ev:
        w(f"- [x] partial `{label}` — {done_ev[key]}")
    else:
        w(f"- [ ] partial `{label}`")
w("")
w("### Implemented slash commands with not-implemented branches\n")
for c in ["/tools <sub>", "/model switch", "/compress (real)", "/yolo loosening", "/approvals mode change", "/steer (live)", "/voice on/off/tts", "/plugins bare update"]:
    w(f"- [ ] slash `{c}`")
w("")
w("### Other G5 surfaces\n")
theme = "Theme switching at runtime (`set_theme` tool, `/skin`; `hermes skin` is done, D293). Official: `hermes_cli/skin*.py`."
browser = "Browser tools with a live backend (live CDP and profile-scoped browser.manage are implemented; browser_dialog still lacks direct behavior coverage). Official: `tools/browser_*.py`, `browser/`."
if "theme switching at runtime" in done_ev:
    w(f"- [x] {theme} — {done_ev['theme switching at runtime']}")
else:
    w(f"- [ ] {theme}")
if "browser tools with a live backend" in done_ev:
    w(f"- [x] {browser} — {done_ev['browser tools with a live backend']}")
else:
    w(f"- [ ] {browser}")
w("")
# The SPA, auth and proxy routers share paths across methods.
routes = json.loads((ROOT / "internal/server/testdata/routes.json").read_text())
if len(routes) != 371:
    raise SystemExit("Unexpected v0.23.6 dashboard route count")
for key in done_ev:
    if key.startswith("http ") and key[5:] not in routes:
        raise SystemExit(f"Unknown dashboard route: {key}")
w("## G7 — Dashboard HTTP and WebSocket routes\n")
w("`scripts/sync_http_contracts.py` reads the pinned Python router decorators, including the memory OAuth prefix and proxy methods. Runtime plugin routes depend on the installed plugins and are outside this static inventory. The source references below are relative to `hermes_cli/`.\n")
sections = {}
for route, locations in routes.items():
    sections.setdefault(locations[0].split(":")[0], []).append(route)
for section, paths in sorted(sections.items()):
    w(f"### `{section}`\n")
    for route in paths:
        evidence = done_ev.get("http " + route)
        note = f" — {evidence}" if evidence else ""
        w(f"- [{'x' if evidence else ' '}] http `{route}`{note}")
    w("")
# --- counts: every `- [ ]` / `- [x]` line is one unit; section headers carry their own tallies.
sec, counts, order_ = None, {}, []
for line in L:
    m = re.match(r"## (G\d)\b", line)
    if m:
        sec = m.group(1); order_.append(sec); counts[sec] = [0, 0]
    elif sec and line.startswith("- [ ] "):
        counts[sec][0] += 1
    elif sec and line.startswith("- [x] "):
        counts[sec][1] += 1
# per-### tallies: rewrite "### title" lines to "### title (N left of M)"
out_lines, i = [], 0
for idx, line in enumerate(L):
    if line.startswith("### "):
        o = d = 0
        for nxt in L[idx+1:]:
            if nxt.startswith("### ") or nxt.startswith("## "): break
            if nxt.startswith("- [ ] "): o += 1
            elif nxt.startswith("- [x] "): d += 1
        nl = "\n" if line.endswith("\n") else ""
        title = re.sub(r" \(\d+ left of \d+\)$", "", line.rstrip("\n"))
        line = f"{title} ({o} left of {o+d}){nl}"
    out_lines.append(line)
L = out_lines
tbl = ["Counting rule: every checkbox line below is one unit (one CLI leaf, one partial flag, one RPC method, one HTTP method and path, one slash command, one tool or one infrastructure item). "
       "Each `###` header shows its own `left of total`; the table sums them per `##` group. `TestRemainingCountsConsistent` re-counts the file and fails on any mismatch.\n",
       "| Group | Open | Done | Total |", "|---|---:|---:|---:|"]
to = td = 0
for g in order_:
    o, d = counts[g]; to += o; td += d
    tbl.append(f"| {g} | {o} | {d} | {o+d} |")
tbl.append(f"| **All** | **{to}** | **{td}** | **{to+td}** |")
tbl.append("")
tbl.append(f"CLI leaves with a registered Go handler (incl. pre-D286 ones not listed here): **{len(done)}**. CLI leaves that still exit 70: **{len(missing)}**.\n")
L = [("\n".join(tbl) if x == "@@COUNTS@@" else x) for x in L]
open(out, "w").write("\n".join(L) + "\n")
print(len(missing), "missing paths written")
