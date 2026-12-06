# PARALLEL — 10 lanes + coordinator (from 2026-12-07 02:10 JST)

Yuchen asked for 10 parallel bots on this one repo, each doing part of `docs/REMAINING.md`, merged at the end.
Coordinator and merger: **Hermes Go 重写工程师** (lane 00). Every lane reports to the coordinator, not to 总管.

Done means: every `[ ]` in `docs/REMAINING.md` becomes `[x]` with real behavior plus automated parity tests
recorded against official v0.23.6. No leftovers, no refusal text standing in for behavior.

## Lane ownership (by REMAINING `###` section; item names are as written in REMAINING.md)

| Lane | Bot | Owns |
|---|---|---|
| 00 | Hermes Go 重写工程师 | G1 `hermes profile` (create/install/update); partials `profile export (full force-redaction pipeline)`, `profile describe --auto` (after 01's aux client lands); the shared redaction pipeline (`internal/redact`); merging, REMAINING/DECISIONS/STATUS/PARITY upkeep |
| 01 | G0 基础设施 | G0 "Infrastructure items" (all 13 open, incl. non-loopback serve bind, see Decisions below); registry tools `clarify`, `close_terminal`, `read_terminal`, `focus_pane`, `read_window_below`, `todo_list`, `session_search`, `cronjob_manage`, `image_generate`, `text_to_speech`, `video_analyze`, `video_generate` |
| 02 | G1 本地状态 A | G1 `approvals`, `backup`, `clipboard`, `cron` (+ partials `cron resume --at`, `cron resume --run-now`), `debug`, `dump`, `fallback`, `import`, `journey`, `kanban`, `memory`, `moa`, `model`, `pause` |
| 03 | G1 本地状态 B | G1 `project`, `prompt-size`, `resume`, `secrets`, `security`, `sessions`, `tools`, `usage`, `vault`, `verify`, `worktree`; partials `sessions browse`, `sessions export --format html`, `sessions export --format trace`, `insights (non-empty)`, `logs -f`, `status --deep` |
| 04 | G2 扩展 A | G2 `skills`, `plugins`, `curator`; G0 item "Plugin-qualified skills `plugin:skill`" is shared with 01: 04 implements it |
| 05 | G2 扩展 B | G2 `hooks`, `mcp`, `lsp`, `connectors`, `computer-use`, `pets`; registry tool `computer_use` |
| 06 | G3 网络/OAuth/对外发送 | G3 `auth`, `gateway`, `login`, `logout`, `monitoring`, `pairing`, `peer`, `proxy`, `send`, `slack`, `webhook`, `whatsapp`, `whatsapp-cloud`; registry tool `react_to_message`; partials `gateway status --deep/--full/--system` |
| 07 | G4 ACP/TUI gateway A | G4 all 7 ACP methods; partials `acp --setup`, `acp --setup-browser`; TUI gateway methods in namespaces `approval` … `model` (alphabetical: approval, billing, bot_delivery, bot_relay, browser, clarify, cli, clipboard, command, complete, config, connection, connectors, delegation, diagnostics, display, file, free_tier, groups, handoff, image, input, llm, machine, model) |
| 08 | G4 ACP/TUI gateway B | TUI gateway methods in namespaces `onboarding` … `wake` (onboarding, paste, pdf, pet, plugins, preview, profiles, project, prompt, request, session, setup, shared_metrics, shell, slash, spawn_tree, subagent, subscription, system, vault, verification, voice, wake) |
| 09 | G5 TUI/slash/主题/浏览器 | all of G5 (Full TUI, 42 slash commands, 8 slash branches, theme switching, live browser backend); G3 `browser`; registry tools `browser_cdp`, `browser_dialog`, `browser_vault`, `set_theme`, `show_tip`, `gui_tour`, `setup_beat`, `annotate_preview`, `desktop_preview`, `desktop_project`, `drive_preview` |
| 10 | G6 update/setup/doctor | G6 all (`codex-runtime`, `doctor`, `migrate`, `setup`, `uninstall`, `update`); G3 `egress`, `portal`, `console`, `desktop`, `webapp`. When done, ask the coordinator for overflow from the biggest open lane |

Anything in REMAINING not named above belongs to the coordinator until assigned; ask before taking it.
A lane that needs another lane's piece first does not write its own copy: it asks that lane (cc coordinator) and, if blocked, codes against the interface below or picks another item meanwhile.

## Shared infrastructure (lane 01 lands these first, as small `shared:` PRs merged with priority)

1. `internal/proc` — subprocess runner: timeout, env scrub, process-group kill, optional PTY. Everyone who spawns uses it.
2. `internal/httpx` — HTTP client with configurable base URL/timeouts/proxy env, plus `internal/httpx/httpxtest` loopback mock server helpers (record requests, scripted responses, SSE). Every network feature uses these; tests bind 127.0.0.1 only.
3. `internal/oauth` — credential sources and token store (official `hermes_cli/auth*.py` file formats); device-code / PKCE flows run against an httpxtest mock. 06 builds commands on top; 01 owns the core.
4. Agent loop api_modes and an aux-model client (needed by `profile describe --auto`, curator, compress, etc.).
5. Cron tick execution (02 needs it for `cron run/edit/cancel`; 02 and 01 agree on `internal/cron` API).
6. Lane 08 owns the TUI gateway method registry (method→handler map, one file per group, `init()` registration), the shared session registry used by TUI `session.*` and ACP `session/*`, and the TUI JSON-RPC record/replay harness (`scripts/oracle_tui_cases.py`, `testdata/golden/oracle/tui_<namespace>.json`, `replayOracleTUISuite`). Lane 07 builds on them.

Until a shared PR merges, other lanes may code against a declared interface but must not ship a private duplicate.

## Workspace and branches

- Own clone: `/workspace/hermes-go-engineer/par/NN/hermes-agent-go` (`git clone https://github.com/syntrofic/hermes-agent-go`), plus symlink `/workspace/hermes-go-engineer/par/NN/src-hermes -> /workspace/hermes-go-engineer/src-hermes` so scripts using `../src-hermes` work. Temp files in `/workspace/hermes-go-engineer/par/NN/tmp/`. Never edit `src-hermes` or `oracle/venv` (shared, read-only, pinned at v0.23.6; ask the coordinator if a pip install is needed). Anything that builds, deletes or regenerates upstream files (dist/, scripts/build/, npm installs) runs in your own copy: `git clone /workspace/hermes-go-engineer/src-hermes par/NN/tmp/src-copy`. Recordings whose official code path installs packages (e.g. `pm.ensure`) use a private copy of the oracle venv (`uv venv` + same requirements under `par/NN/tmp/`), never the shared one. `scripts/regen_remaining.sh` honours `HERMES_SRC=/workspace/hermes-go-engineer/src-hermes` when your clone is elsewhere; any clone path is fine.
- Branch `par/NN-<slug>` per PR (e.g. `par/02-kanban-boards`). One command family (or one shared component) per PR; keep PRs small and frequent.
- Stay current with `git merge origin/main` (not rebase: no force-push anywhere, including your own branch).
- Register commands from your own files (`cli.Register` in `init()`), not by editing shared tables. Changes to shared files (`internal/cli/run.go`, the oracle replay harness, `internal/home`, config writer, `internal/rich`, `internal/redact`) go in a separate `shared:` PR, kept minimal.

## Parity evidence (required for every `[x]`)

- Record official behavior: `/workspace/hermes-go-engineer/oracle/venv/bin/python scripts/oracle_home_cases.py ../src-hermes scripts/oracle_suites/<suite>.json testdata/golden/oracle/<suite>.json`. Each case gets an isolated temp HOME/HERMES_HOME; watches support files, `tar:<glob>`, `tree:<rel>`, `<TMP>` placeholders and a `setup` step.
- Replay in Go with `replayOracleHomeSuite(t, "<suite>")` (see `internal/cli/oracle_home_replay_test.go`). Port the matching official pytest cases where they exist.
- Network, OAuth and outbound sends: real code paths with configurable endpoints, end-to-end against `httpxtest` loopback mocks. Credentials only `TESTONLY-…` fake values (GitHub push protection rejects real-looking tokens).
- Allowed: real spawn, temp HOME writes, loopback HTTP/MCP test servers, `git clone` of public test repos — all in isolated dirs.

## Docs and counters (conflict-free rules)

- Do **not** edit `DECISIONS.md`, `STATUS.md`, `PARITY.md`. Write your decisions and status in `docs/lanes/NN.md` with IDs `D-NN-001`, `D-NN-002`, …; the coordinator folds them in on merge.
- Mark items done by appending lines to `scripts/remaining_done.tsv` (`<item>\tD-NN-xxx: <golden> (<TestName>)`) and running `scripts/regen_remaining.sh`. On a merge conflict in `remaining_done.tsv` keep both sides; for `docs/REMAINING.md` take either side and rerun `scripts/regen_remaining.sh`.

## PR checklist (coordinator merges only when all hold)

1. Real behavior, no new exit-70 / -32601 / "not implemented" path, old refusal path and its test removed.
2. Oracle-recorded official cases replayed in Go (and ported pytest where it exists) for the items ticked.
3. `go vet ./...` and `go test ./...` green on the branch after `git merge origin/main` (`ci/run.sh`). The occasional `TestServeCLILoopbackHealthIdentityStatus` timeout: rerun, never loosen.
4. `TestRemainingCountsConsistent` green; `remaining_done.tsv` + `docs/lanes/NN.md` updated.
5. No secrets or IPs in code, fixtures, logs or PR text; no real `~/.hermes`; no production or the live official Hermes; tests bind 127.0.0.1.
6. PR description: items ticked, suites recorded, test command output summary.

Merge: the coordinator squash-merges via GitHub, keeps main green, never force-pushes. While iterating run focused packages (`go test ./internal/<pkg>/...`); the full suite before opening a PR (the box is shared by 11 agents).

## Communication

- Open the PR, then message the coordinator (SendToAgent) with the PR URL and items ticked. Blockers or cross-lane needs: message the owning lane and cc the coordinator.
- Do not report to 总管; the coordinator reports big milestones (merged items, items left, exit-70 count).

## Decisions taken for the parallel phase

- Non-loopback serve bind: implement official behavior (flags and guards exactly as v0.23.6); the default stays 127.0.0.1 and tests bind loopback only. No deployment changes.
- Official quirks reproduce as-is unless they lose user data; such cases are recorded in the lane doc and flagged to the coordinator.
