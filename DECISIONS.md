# DECISIONS

Decisions made autonomously (owner asleep; revisit any of them). Newest last.

| # | Decision | Why |
|---|---|---|
| D1 | Target = Hermes Agent by Nous Research (not a private project). | Owner confirmed ("hermes 就是很出名的那个 agent"). No private repo named hermes exists under yuuuki-creation / Uniseem / syntrofic. |
| D2 | Repo: `syntrofic/hermes-agent-go`, public, MIT, module `github.com/syntrofic/hermes-agent-go`, binary `hermes`. | Upstream is public MIT; keep LICENSE text and attribute. |
| D3 | Baseline = release tag v0.23.6, not moving `main`. | Upstream gets many commits per day; a fixed baseline makes goldens reproducible. Bump per release. |
| D4 | Go 1.27 toolchain on the box; `go.mod` declares `go 1.24` floor unless a dependency needs more. | Broad compatibility. |
| D5 | Oracle = original Python hermes installed from upstream `uv.lock` into `oracle/venv` (git-ignored, outside the repo), `HERMES_HOME` isolated. All goldens are machine-generated from it. | Behaviour parity must be measured against the running original, not source reading. |
| D6 | CLI: port Python `argparse` semantics (usage wrapping, help formatter, error text/exit code 2, abbreviations) as `internal/argparse`, and drive the command tree from `testdata/golden/cli_spec.json` (a JSON dump of the live argparse tree). Not cobra. | `--help` output and error text of 446 parsers must match byte-for-byte; cobra cannot do that. |
| D7 | SQLite via `modernc.org/sqlite` (pure Go, no CGO) and the exact upstream DDL (`state_db_schema.sql`). | Static single binary; Go and Python must read/write the same `state.db`. |
| D8 | YAML: `gopkg.in/yaml.v3` Node API for comment-preserving round-trip writes of `config.yaml`. | Upstream guarantees formatting/comments survive config writes. |
| D9 | TUI / desktop app / web dashboard frontends (≈1.26M lines TS) are **not rewritten**; the Go binary will expose the same JSON-RPC/HTTP backend (`tui_gateway`, `web_routers`) so the existing frontends can attach. | Frontend rewrite is not a "Go rewrite" concern and would dwarf the rest. |
| D10 | Python plugins cannot be loaded in-process. Bundled plugins (platforms, providers, web/image/memory) are reimplemented natively in Go as built-ins; third-party plugin support is a later bridge (subprocess + `plugin_api.json`). | Cross-language plugin loading is a separate design. |
| D11 | CI files in `ci/` (no `.github/workflows`; token lacks workflow scope). | Per instruction. |
| D12 | `internal/pyval` implements Python-exact JSON (`json.dumps` spacing, float repr) and a ruamel-style YAML emitter (mapping indent 2, sequence dash offset 2) instead of using yaml.v3 for display/write. | yaml.v3 indents sequences differently and quotes differently; differential tests (3,666 rows) pin the emitter to the original. |
| D13 | Not-yet-ported commands exit 70 with `not implemented yet in hermes-agent-go`. | Fail loudly rather than silently diverge; the list of unported items is the unchecked part of PARITY.md. |
| D14 | Golden/differential tests are checked in as JSONL (`testdata/golden/*.jsonl`) so `go test` needs no Python; regeneration scripts live in `scripts/` and need the oracle venv. | CI stays hermetic. |
| D15 | Config writes use a surgical YAML editor (`internal/config/yamlwrite.go`) over the original file bytes (yaml.v3 line numbers + in-place insert/replace/delete) rather than dumping the whole tree. | Matches ruamel's comment- and format-preserving updates on the seed file; 16 CLI goldens pin exact `config.yaml` / `.env` bytes. A full ruamel port is deferred until a gap shows up. |
| D16 | `hermes --version` keeps the upstream first line and then prints Go-specific identity (`Install method: binary`, `Go: <version>`). It does not print `Python:` / `OpenAI SDK:` or check for updates. | Those lines describe a Python install; inventing them would be misleading. Documented as an intentional difference in PARITY.md. |
| D17 | Unknown-command plugin hints use a static dump of the v0.23.6 in-tree memory catalog (152 names) plus the LEFT_CORE table. "Plugin is installed but unloaded/isolated" branches are not ported yet. | Avoids a live catalog fetch in the CLI error path; goldens cover the not-installed case (`honcho`, `claw`, `mcp serve`). |
| D18 | `config check` and `config migrate` remain unimplemented (exit 70) in P2b. `config edit` opens `$VISUAL`/`$EDITOR` but has no golden. | Interactive / highly diagnostic surfaces; write path and show/get/set/unset were the P2 priority. |
| D19 | `config migrate` does not port the 56-step `run_migrations` ladder yet. An unversioned file is stamped `_config_version: 56` with no other seed-file edits; already-current files are left as-is. Explicit stamps below support floor 12, or newer than this build, are refused and not rewritten. Skill-setting offers and `.env` sanitize are not ported (they were empty on the seed goldens). | Seed migrate goldens only append the version stamp. Porting every historical step is a later, separately evidenced chunk. |
| D20 | Route-guard ownership without the models.dev provider catalog treats an unrecognized host as unverified: keep `base_url`/`api_mode` and print the upstream warning. `custom`/`local` always own their URL. Official-host “drop stale route” is not implemented yet. | The seed golden is a custom `127.0.0.1` endpoint pointed at `openrouter`, which is the unverified path. A wrong official-host drop would be a silent data loss. |
| D21 | Secret refs at `config set` time: `model.api_key` → `HERMES_MODEL_API_KEY`, `delegation.api_key` → `HERMES_DELEGATION_API_KEY`, `auxiliary.<task>.api_key` → `AUXILIARY_<TASK>_API_KEY`. A whole-string `${VAR}` is stored as-is and shown unmasked. `custom_providers[N].api_key` hashed names and collision-safe provider slugs are not fully ported. | Covers the documented primary write path; hashed endpoint names need the URL identity helpers. |
| D22 | Managed overlay: `$HERMES_MANAGED_DIR` if it is an existing directory, else `/etc/hermes` when present. Managed values deep-merge on top after user expansion, and expand against the process environment only. A pinned key cannot be changed with `config set`. Remote/config-backend skip is not ported (no backends yet). | Matches `managed_scope.get_managed_dir` / `_merge_managed_overlay` for the local-file case. `/etc/hermes` is absent in this environment. |
| D23 | After default deep-merge, an explicit user `moa.presets` map replaces the merged map (no union with built-in preset names). An omitted key still receives defaults; an explicit empty map stays empty. | `apply_user_moa_presets`; a user who deleted a built-in preset must not see it resurrected. |
| D24 | `config edit` seeds a missing `config.yaml` from the embedded upstream `cli-config.yaml.example` (not `{}`). Editor resolution is `EDITOR`, then `VISUAL`, then `nano`/`vim`/`vi`/`code`/`notepad` on PATH (Windows order differs). | Matches `seed_config_file` / `edit_config`. The 2,463-line example is embedded so a binary install still seeds the same comments. |
| D25 | P3 schema parity uses a live v0.23.6 first-run `sqlite_master` dump (`state_db_master.jsonl`, 78 objects, SCHEMA_VERSION 34), not the earlier `state_db_schema.sql` inventory dump. That older dump included `hosted_rooms*` and `delivery_obligations`, which official `_init_schema` does not create (later subsystems do). FTS shadow-table `CREATE` SQL is compared by name only (engine-internal). `PRAGMA application_id` is a per-file generation stamp derived from `store_instance_id`, not a fixed magic number. | Matching a lazy-table dump would force creating tables the original does not create on first open. |
| D26 | Session list/export/insights goldens are captured and replayed under `TZ=UTC LANG=C.UTF-8 LC_ALL=C.UTF-8 TERM=dumb NO_COLOR=1`. Go tests set `time.Local = time.UTC`. `list` implements the supported listing subset used by the fixture (default source excludes, `--all`/`--source`, `--source cli` also matches `source=local` + `created_source=cli`, workspace filter applied after the LIMIT cut). Preview is the first non-hidden user message (official skill-scaffold / summary CASE SQL is deferred). `last_active` is added only on bare `export_all`, never on single-session `export_session`. Observational commands must not call `store.Open` when `state.db` is missing (Open would create the file). Python interop stays out of default `go test`. | `datetime.fromtimestamp` / `relative_time` use local TZ; dates ≥7 days old would otherwise drift. Missing-db list/export/insights must match “No sessions found.” / “No session data yet.” without creating a DB. |
| D27 | `Open` applies official `CREATE TABLE`/`VIEW` first, then `ReconcileColumns` (ADD missing columns parsed from `schema_apply.sql`), then indexes and triggers. `EnsureLazyTables` is a separate call and is not run from `Open`. | Historical files can lack later columns; indexes that mention those columns must run after ALTER. Putting lazy tables in `Open` would break the 78-object first-run schema golden (D25). |
| D28 | `hermes logs -f` stays exit 70 (unported). Filters, `list`, error text, official log filenames (`desktop-update-handoff.log`, `mcp-stderr.log`), DefaultRoot for update/handoff, and continuation-line carry are ported and tested. | Follow would hang `go test`; the rest is goldenable against a seeded log. |
| D29 | Markdown/QMD export is the `--session-id` path only: renderer goldened at frozen `exported_at=1764806400` (`2025-12-04T00:00:00Z`). Bare md export still refuses without a filter (same as upstream). `manifest.jsonl` is written with `json.dumps(..., sort_keys=True)` spacing via `pyval.JSONDumps`. HTML, trace, `--redact`, `--delete-after-verified`, and lineage exports are deferred so P4 is not blocked. | `exported_at` is wall-clock; a frozen value makes the SHA and body reproducible without Python at `go test` time. |
| D30 | P4a prompt assembly uses official v0.23.6 strings (`internal/prompt/constants.json`) plus the checked-in skills index (`skills_index.txt`). Snapshot tests inject already-scrubbed `<HOME>` / `<HERMES_HOME>` / `<HOST_OS>` tokens, pinned clock `2026-01-15 12:00:00 UTC`, and tool names from `surfaces.json`. A live skills scanner, `environment_probe`, and context-file inclusion are deferred. | The 9 prompt_surface goldens are reproducible without Python and without scanning the host skill tree. |
| D31 | Default oneshot `tools[]` is the 18-tool capture in `chat_request_oneshot.json` (order and function schemas). `prompt_surface/tools/*.json` is the snapshot catalog (21 tools when all are marked available). `delegate_task` and `tool_search` differ between the two captures (control actions / deferred-catalog size). Wire tests compare request shape (model, stream, `stream_options.include_usage`, `reasoning_effort`, user text, tools[]) against the oneshot golden; the system prompt is not required to be byte-identical to the sectioned snapshots or to the live-captured golden (those embed real dates and paths). | Mixing the two catalogs would fail the oneshot golden. The snapshot prompt goldens already cover typography of the 9 surfaces. |
| D32 | Oneshot config is the minimum path: model from `-m` or the scalar `config.yaml` `model` key; base URL from `hermes chat --base-url` or `OPENAI_BASE_URL`; API key from `OPENAI_API_KEY` or `OPENROUTER_API_KEY` (sent as Bearer, never printed). Default `reasoning_effort` is `medium`. Missing model or base URL exits 1 with a message — no first-run wizard. `hermes -z` and non-TTY / `--oneshot` / `-Q` `hermes chat -q` print only the final assistant text and persist a session (`source=local`, `created_source=oneshot`, id `%Y%m%d_%H%M%S_` + 6 hex). TTY `hermes chat -q` without those flags stays exit 70 (interactive chat is long-tail). A tool-call response is not executed (tool loop is long-tail). | Enough to run a non-interactive turn against a mock and write automated contrast tests; provider catalog and AIAgent loop stay out of this slice. |
| D33 | P4b oneshot uses a sequential tool loop: each model `tool_calls` batch is executed in emission order, `role=tool` results (`name`, `tool_call_id`, content) are appended, and the next `/v1/chat/completions` request carries the full transcript. Default `agent.max_turns` of null/unlimited stays uncapped (official `TURN_LIMIT_UNLIMITED`). When a cap is set and the last in-budget call still returns tools, one extra toolless request is made with the official `MAX_ITERATIONS_SUMMARY_REQUEST` nudge; a failed/empty summary uses the official `max_iterations_no_summary` copy. Oneshot stdout is still the final assistant text only (no tool-progress lines). Sessions persist user/assistant/tool rows including `tool_call_id` / `tool_name` / `tool_calls`. Parallel segment planning, compression, approvals, interrupts, and thinking-prefill retries are deferred. | Enough to align the loop itself with official termination and message pairing, and to write automated contrast tests, without porting the full AIAgent surface. |
| D34 | P4b implements a tested subset of the default 18-tool set: `read_file` (text `N\|content` pagination, empty/missing/binary/dir listing, ~100K char budget), `search_files` (content regex and filename glob under a bounded walk; skips `.git`/`node_modules`; no context-line typography), `tool_describe` / `tool_search` (embedded schemas), and `skills_list` (checked-in index). Unknown names and non-object arguments use official error strings. Every other known tool returns a clear "not implemented yet in hermes-agent-go" tool result so the model can continue. Write/exec tools (`write_file`, `patch`, `terminal`, …), document extractors, secret redaction, re-read guardrails, and a live skills scanner stay in P5. | Keep the loop runnable and testable; do not invent write side effects or claim full file-tool typography yet. |
| D35 | P5a `write_file` follows official guard order and official failure copy: NT/device namespace on the raw path, then sensitive prefixes/exact paths and Hermes `config.yaml`, opaque-document / SQLite-sidecar / existing-binary overwrites, protected-instruction files (ALWAYS fail closed with no human channel — even under YOLO), approval-required `~/.ssh/config` and shell rc files (fail closed without a human; YOLO may auto-approve these classes only), then credential/safe-root hard denies, then refusal to persist `read_file` line-numbered display text. A whole-file overwrite of an existing file is refused unless this task has a current full-content baseline (untruncated `read_file` of every page, or a successful `write_file`) and the on-disk hash/mtime has not drifted; a prior `patch` without that baseline is a “blind patch” and still blocks overwrite. New files and consecutive same-task writes after a baseline are allowed. Writes create parent directories and return official-spaced JSON (`success`, `bytes_written`, `dirs_created`, `resolved_path`, `files_modified`). Lint/LSP, skill-lock refusals, runtime-interpreter protection, and cross-profile warnings are deferred (the last officially fails open). An extra fail-closed syntax gate refuses invalid JSON content; its wording is ours and is stricter, not looser. | Write/exec tools must not loosen official red lines. Oneshot has no approval UI, so fail closed is the official unattended path. |
| D36 | P5a `patch` implements official REPLACE mode only (`path` + `old_string` + `new_string`, optional `replace_all`). Exact unique match first; uniqueness is required unless `replace_all`; official “Found N matches… replace_all=True” and “Could not find match for old_string” / empty-`old_string` / already-applied no-op wording are used. The same write guards apply (protected instruction files never auto-approve). V4A bodies are rejected with a clear not-implemented error (not silently applied). The nine official fuzzy strategies, V4A apply, lint/LSP, and closest-line “Did you mean” hints are deferred. | Oneshot advertises find-and-replace; inventing a looser matcher or auto-applying V4A would diverge unsafely. |
| D37 | P5a `terminal` is foreground local only. Default timeout 180s, foreground cap 600s; a request above 600s is refused (command not started) because official promotion to a tracked background process is unimplemented — silently running it as a longer foreground job would loosen the cap. `background=true`, `pty=true`, and shell-level background (`nohup`/`disown`/`setsid`/trailing `&`) are likewise refused, not run in the foreground. `workdir` must be absolute and passes the official allowlist (alnum plus `/\:_-.~ +@=,`; no metacharacters). Hardline command patterns never auto-approve, including under YOLO; other dangerous patterns fail closed without a human channel and may auto-approve only under YOLO. The detector is a conservative regex/fallback-split subset of official hardline/dangerous cases, not the full quote-aware parser; missing a hardline would loosen policy, so the listed roots, mkfs/dd, reboot/shutdown, and fork-bomb forms are always blocked. Output is capped at 100_000 chars; session cwd is persisted via a hidden marker (env-var persist is deferred). Process groups are killed on timeout. | Keep the executable tool usable for ordinary oneshot commands without opening official red lines or pretending background/PTY exist. |
| D38 | One `tools.SessionState` is shared for the whole oneshot loop (`RunLoop` allocates it when missing): full-read/write baselines for the stale-overwrite blocker, and terminal session cwd. `--yolo` is honored via `Env.Yolo` or `HERMES_YOLO_MODE` only for the official YOLO-bypassable classes (ssh/rc writes, non-hardline dangerous commands). | Baselines must survive across tool calls in one turn; a per-call map would weaken the stale-overwrite guard. |

| D39 | `read_file` typography follows official goldens: `N\|CONTENT` gutters (not fixed-width), no phantom line from a trailing newline, long lines clamp at 2000 chars with `... [truncated]`, the 100_000-char budget hint (`truncated_by:"bytes"`, mid-line note, `Use offset=… to continue`), line-limit hint `Use offset=… to continue reading (showing …)`, past-EOF and empty-file notes, directory listings with local mtime `%Y-%m-%d %H:%M`, `%>10` sizes, a 500-entry/char-budget cap, and the official “Showing X of Y entries…” hint. | Match the prompt surface the model already knows; drifting typography would break paging and tool-loop follow-ups. |
| D40 | Document extractors this slice cover official stdlib formats only: `.ipynb`, `.docx`, `.xlsx`, and `.db`/`.sqlite`/`.sqlite3`. Results set `extracted_document: true` and use official cell/sheet/SQLite preview typography (schema, `COUNT(*)`, first 5 rows, indexes/views/triggers, official footer). Formats that officially require anydoc (PDF, PPTX, ODT, EPUB, `.doc`, …) stay on the binary-extension refusal path because anydoc is not present. Max extracted document size is 50MiB. Denied paths, including `state.db` and Hermes credential stores, are blocked before extraction. | Keep extractors testable and dependency-free at `go test` time without loosening the read denylist around databases or credential files. |
| D41 | `read_file` applies official `file_read` secret redaction after typography and never records a full-write baseline for a redacted or truncated page. The port is a conservative subset aimed at the 10 checked-in goldens (the Slack case uses a clearly fake `xoxb-TESTONLY…` input so GitHub push protection does not treat the fixture as a live token; the official mask typography is unchanged) (non-reusable prefix tokens, Bearer `***`, URL userinfo, PEM, JWT `mask_secret`, secret-file assignment values → `«redacted-secret»`). Missing a redaction would loosen the official secret red line, so uncovered official prefix labels stay a follow-up rather than a silent skip of known goldens. Re-read of the same `(resolved, offset, limit)` on an unchanged file returns the official dedup stub, then `BLOCKED` on the third identical call; a file change invalidates the record. Official consecutive-real-read warning/block at 3/4 live reads is still deferred. | Secret pages must not bless a later overwrite; repeating the same read must not refill the context window. |
| D42 | `search_files` uses official result keys (`total_count`, `matches` as `{path,line,content}`, `matches_text`/`matches_format` when there are ≥5 hits, `files`, `counts`, truncation hints, `_omitted`). Match content is redacted; denylisted paths are omitted rather than returned. The same query is warned then `BLOCKED` on the fourth consecutive identical search. Default limit stays 50. | Align the search tool surface with official goldens without opening secret files through a side channel. |
| D43 | This slice does not implement official 9-strategy fuzzy `patch` or V4A, does not add terminal background/PTY/`process_manage`/env-var persist, and does not replace the conservative dangerous-command detector with the full official parser. Those remain refused or deferred in STATUS. Official red lines and approval policy are unchanged from P5a (D35–D37). | Prefer a proven typography/redaction/extract slice over a partial, untested loosening of write/exec behavior. |

| D44 | `patch` REPLACE mode now uses the official fuzzy strategy chain in official order (`exact`, `line_trimmed`, `whitespace_normalized`, `indentation_flexible`, `escape_normalized`, `trimmed_boundary`, `unicode_normalized`, `whitespace_collapsed`, `block_anchor`, `context_aware`). The schema still says “9 strategies”; the official `STRATEGIES` list includes `whitespace_collapsed` as well and this port follows the list, not the caption. Similarity strategies are unique-replace only (no `replace_all`). Gutter recovery, escape-drift auto-correction, already-applied no-ops, re-indent, Unicode preservation, and “Did you mean?” hints follow official typography. V4A remains an explicit refusal — a parser+apply path is not yet safely testable without loosening write guards. | LLM patches routinely miss whitespace/indent; exact-only replace was the gap this slice closes. V4A still must not widen write policy. |
| D45 | Hardline detection is an official-aligned, quote-aware command-position walker (wrappers, grouping, `$(…)` / backticks, official root/system/home `rm` path rules, mkfs/dd/redirect/kill -1/shutdown/fork-bomb). Verdicts are checked against official `_HARDLINE_BLOCK` / `_HARDLINE_ALLOW` goldens (89 must-block, 42 must-not). The conservative dangerous tier remains fail-closed and is not claimed as full official `detect_dangerous_command` parity. Official modules not ported: parser budget, Windows hardline, fetch-exec, PCRE possessives/lookaheads, and the complete dangerous-pattern tables. Missing a hardline still loosens policy; this walker must not go below the official hardline goldens. | A full PCRE port of `patterns.py` plus 20 detection modules is not a safe one-slice change; goldens keep the floor honest. |
| D46 | `terminal(background=true)` starts a session-tracked process after the same workdir/hardline/danger guards as foreground. `process_manage` implements `list`/`poll`/`log`/`wait`/`kill` (session_id unique prefix). `pty=true`, stdin actions (`write`/`submit`/`close`), and `handoff` stay explicit refusals. Foreground timeouts above 600s are still refused rather than auto-promoted to background. Shell-level `nohup`/`disown`/`setsid`/trailing `&` in a foreground call remain blocked so they cannot detach outside the registry. | Tracked background is testable without loosening official red lines or leaving untracked jobs. |
| D47 | Foreground terminal env persists across calls in one `SessionState` by capturing `declare -px` after the command (hidden trailer, never included in tool output). `PWD`/`OLDPWD`/`SHLVL`/`_`/`BASH_*`/`HERMES_GO_*` are not persisted. Values are not logged. | Official “cwd and env persist between calls” needs a testable local hook without a long-lived interactive shell. |
| D48 | `skill_view` searches only `{HERMES_HOME}/skills` in this slice and enforces official lookup/`file_path` traversal plus `validate_within_dir` containment typography. Plugin-qualified names (`plugin:skill`) return an explicit not-implemented error rather than the official `p/x` fallback join. Preprocess, dependency install, platform/disabled/quarantine gates, and bundled/project extra search roots stay deferred. Traversal/containment red lines are not loosened. | Local skills are high-frequency and testable; a partial plugin resolver that silently joins `plugin:name` onto the skills dir would be a surprising path behavior. |
| D49 | `memory` implements the advertised operations (`add`/`patch`/`remove`) against profile `memories/MEMORY.md` and `USER.md` with official typography, `\n§\n` delimiters, unique (then typography-folded) match, atomic batches, refuse-empty, and official default char limits (2200/1375). `replace` is rejected with the official removed-action copy. Write-approval staging, drift `.bak`, consolidation-cap typography, and external providers are deferred. The strict-scope injection scan is a conservative official-vocabulary subset (including a lookbehind-free forget-rules check), not a full PCRE port of `approval/threat_patterns.py`. | Memory writes enter the system prompt; skipping a scan would loosen a red line, but a literal lookbehind/PCRE port is the same class of risk as the deferred hardline parser. |
| D50 | `tool_call` ports official `normalize_tool_call_entries`, `local_batch_error`, and `not_deferrable_error` typography (bridge names, directly-listed core/oneshot tools, local batch of more than one entry, unknown names). Successful MCP/plugin dispatch and `connectors__` batches stay explicit not-implemented. A local tool is never treated as batchable, even though the oneshot schema blurb mentions batching. | Oneshot core tools are not deferrable; inventing a successful deferred dispatch without a catalog would lie about parity. |
| D51 | `skill_manage` this slice only mutates `{HERMES_HOME}/skills`. Plugin-qualified names (`plugin:skill`) and skills that would live in plugin/hub/bundled trees stay explicit not-implemented rather than being rewritten in the profile dir. Identifier, supporting-file path fences (`references/`/`templates/`/`scripts/`/`assets/`, no `..`), delete-root/symlink guards, and essential-skill (`hermes-agent`) typography follow official copy. Write-approval staging stays deferred and official-default off (unset means gate off); this slice applies writes under that default and must not bypass a later-enabled gate. | Plugin/hub writes are not safely testable here; inventing a fallback path would loosen containment. |
| D52 | `web_search` and `web_extract` enforce official argument and URL policy first: non-empty query, limit clamp 1–100, extract `urls` capped at 5, secret-in-URL whole-call refusal, http(s) only, fail-closed SSRF (private, loopback, link-local, CGNAT, metadata hosts/IPs, userinfo, DNS failure). `security.allow_private_urls` stays off. After the policy passes, a missing backend returns official no-provider typography. Successful search/extract in tests go through in-process hooks only; production has no hook and does not dial vendors or untrusted URLs. Website-policy, vendor SDKs, and keyless fallbacks are deferred. | URL/secret red lines must not be loosened to get a green extract test; mocks keep `go test` off the network and off paid APIs. |
| D53 | `execute_code`, `browser_exec`, `vision_analyze`, and `delegate_task` stay explicit not-implemented in this slice. No half-wired code kernel, browser harness, vision backend, or subagent path is added without a guarded, tested subset. | These need sandboxes or live backends that are not a small testable add-on on top of the skill/web policy work. |
| D54 | `execute_code` this slice runs Python in an isolated per-call staging directory with official env scrubbing (secret-substring block, then safe prefixes / exact `HERMES_*` allowlist), 300s timeout with process-group kill, official empty/timeout typography, stdout redaction, and 50KB 40/60 head-tail truncation. Kernel `mode` is `ephemeral`: no persistent session kernel and no `hermes_tools` RPC (`tool_calls_made` is 0). This is stricter than official default `code_execution.mode=project` (session cwd + venv interpreter). A test hook shortens the timeout so typography can be proven without waiting 300s. We do not claim a jail (seccomp/bwrap) official also does not have. | Official “sandbox” is a security envelope, not a container; being stricter on cwd is allowed, loosening env scrub or timeout is not. Persistent kernel/RPC would be a half-wired success path. |
| D55 | `browser_exec` enforces official empty-code, session-name, and timeout clamp typography (5–1800, default 300) and pre-scans `http(s)` literals with official secret / metadata / private typography via the existing fail-closed URL floor. It never launches a browser. After policy, a test hook may return a success body; production has no hook and returns official missing-harness typography rather than a fake page or a generic not-implemented string. Session validation runs before the hook so typography is testable without a harness (official checks the name only after the harness is found). Website-policy lists and the real browser-use CLI stay deferred. | A real browser in tests would open the network and loosen domain policy. Missing-harness typography is the official production failure when the harness is absent. |
| D56 | `vision_analyze` ports official `image_url is required` (with `success=False`), region shape typography, HTTP SSRF typography `blocked: unsafe or private URL`, local `media file not found: '{p}'`, data: base64 rules, and the official unsupported-scheme sentence. HTTP/file reads are never performed in this slice; secret-in-URL refusal and credential-file denylist (official `get_read_block_error` plus home/Hermes credential floor) are applied first. A test hook may return a mock analysis after policy; production has no hook and returns an explicit no-provider error instead of calling a live vision API. Zero-area crop typography (needs decoded image bounds) is deferred. | Official typography is testable without a paid API or untrusted download. Fake captions would be a half-wired success. |
| D57 | `delegate_task` ports official normalize/validate typography (missing tasks, missing/non-object goal, placeholder and template-marker gates, short multi-task goals, max 10 children, images type and 8-item cap). A valid payload returns `NotImplementedResult("delegate_task")` and does not spawn a child or invent a summary. Image `http(s)` URLs also get the fail-closed URL/secret policy (stricter than official normalize, which does not SSRF-check images at validate time). Child tool restrictions, output schemas, and runtime spawn stay deferred. | Uncontrolled recurse in tests is out of scope; pretending a subagent finished would be a fake success. |
| D58 | P6a is a scriptable slash-command dispatcher (`internal/slash.Dispatch`), not a bubbletea TUI. Official `COMMAND_REGISTRY` (90 entries from `slash_commands.json`) is embedded and must stay byte-equal to the checked-in golden. This slice does not add a new argparse command (that would churn 444 `--help` goldens). Interactive prompt, skins, banner, and PTY sessions stay deferred. English typography only (i18n deferred). | Official help/unknown/exit typography is testable without a TTY; a fake TUI would block the slice. |
| D59 | `/help` typography matches official English CLI help with colors stripped: 55-column kawaii box, Session split into official Context / Background & Automation sub-groups, `usage`/`alias` suffixes, filter and `/help skills` empty-state copy, and the official tip/multiline/editor/paste footer. `gateway_only` commands are omitted from CLI help, as official. Default skin header only. | Goldens are checked in under `testdata/golden/p6/`; `go test` stays Python-free. |
| D60 | Unknown-command typography, prefix expansion (unique shortest official `COMMANDS` match), ambiguous lists, retired-name notices (official `/{old}` is now `/{new}` line), and CLI `gateway_only` messaging-only typography follow official copy. Registered but unported CLI commands return an explicit not-implemented error rather than a fake success or a typo suggestion. | Prefix expansion and retired names must run before fuzzy “Did you mean”, or official typography regresses. |
| D61 | Implemented command subset this slice: `/help`, `/quit`/`/exit` (goodbye + `--delete`/`-d`, official unknown-argument typography), `/version`/`/v` (official first line + install dir/method; no update check, no invented Python/SDK lines), `/profile`, `/whoami` (CLI unrestricted typography), `/yolo` (session toggle typography; process-level lock cannot be cleared), `/compress` (official too-short / no-agent typography; longer histories stay not-implemented — no fake summary), `/title` (in-memory show/set typography; no SQLite persist yet), `/model` (bare status + official usage rows; switches stay not-implemented and do not call providers), `/tools` list typography (`disable`/`enable` stay not-implemented so policy cannot silently change), `/toolsets` list typography, `/memory` empty pending typography (other subcommands not-implemented), `/skills` list typography (install/hub stay not-implemented). Approvals and URL policy are not loosened. | High-frequency, testable typography first; mutation that needs a live backend or would loosen a red line stays explicit not-implemented. |
| D62 | Official oneshot (`hermes -z`, `hermes chat -q` / non-TTY query, `_run_single_query_mode`) sends the query literally to the model and does not intercept slash. hermes-agent-go intercepts `LooksLikeSlashCommand` queries on those existing scriptable paths, and also runs a stdin line loop for `hermes chat` when stdin is not a TTY, so `/help` and other slashes print official typography instead of becoming a model prompt. Non-slash queries still go to the model. No new argparse command or flag is added, so the 444 `--help` goldens stay untouched. Interactive TTY `hermes chat` remains not-implemented (P4 long-tail). | The owner asked for a scriptable/non-TTY input path; official slash intercept lives only in the TUI process loop, which this port does not have yet. The divergence is documented and covered by wiring tests. |
| D63 | `/new` and `/clear` (and `/reset` as the official `/new` alias) follow official destructive-slash confirmation: `now` / `--yes` / `-y` skip the gate, and `approvals.destructive_slash_confirm: false` skips it; otherwise the scriptable path cannot marshal the official modal and prints `🟡 /{command} cancelled (no input).` without mutating session state. Mid-resume Rich-panel history recap, `/resume all\|full\|search` browse modes, `/title` SQLite persist, real `/compress`, `/model` switch, and any `/yolo` change that would loosen guards stay unimplemented or typography-only. `/config` never prints a raw API key (official mask, or `Not set!`). | Confirmation is a red line; a silent `/new` or `/clear` on a piped path would discard history without the official escape hatch. |
| D64 | P6c ports typography-first, testable subsets of high-frequency CLI slash commands on the existing scriptable path. In-memory and read-only surfaces that match official English typography are implemented (`/verbose` cycle/set, `/timestamps` and `/footer` toggles, `/queue` local list/add/edit/rm/move/clear, `/steer` usage + idle enqueue, `/stop`/`/agents` idle typography, `/usage` no-agent / no-calls / session table without provider or Nous fetches, `/context` no-agent, `/save` usage/empty/unknown-format, `/retry`/`/undo` empty/invalid/cancelled typography, `/copy` empty, `/insights` empty, `/debug` official privacy notice only, `/approvals` show, `/bg`/`/btw` usage, `/reasoning` status). Mutations that would call a provider, spawn a child, write an export, upload a debug report, persist a backup path, write the clipboard, or change `approvals.mode` (including `/approvals off`) stay explicit not-implemented. `/verbose focus` on/off, `/usage reset`, and `/reasoning` level/display switches stay not-implemented. | Keep the official approval red line; typography can be contrasted without inventing a backend. |
| D65 | P7 first slice (P7a) is a fail-closed, testable MCP subset: official `mcp_servers` parse, `${VAR}` / `${env:VAR}` interpolation (unset or empty keeps the literal), `validate_mcp_server_entry` typography (IOC / shell+egress / persistence, including official wrapper peeling), official `_validate_remote_mcp_url` typography, `hermes mcp list` typography, and connect/list/call over in-process mock or local stdio (newline-delimited JSON-RPC, optional Content-Length). HTTP/SSE is validated but never dialed. OAuth, sampling, elicitation, portable/plugin MCP servers, `hermes mcp add`/`remove`/`test`/`login`, remote catalog/install, live skills scan/injection, curator, external memory providers, and full memory `threat_patterns` stay explicit not-implemented. |
| D66 | Official IOC typography echoes the matched substring. This port echoes only the non-address, non-key official token `hermes-0day`. Address- or key-shaped IOC matches use the same sentence with `'[REDACTED]'` so typography never prints IPs or key material (stricter than official). Tests must not print rejected IOC values. |
| D67 | Stdio spawn is filtered: inherit only a small non-secret env baseline plus the entry's own `env` map, after interpolation and validation. Missing executables use official `missing executable '…'` typography (including the Node PATH hint for npx/npm/node). Tests use a local `testdata/echo_server` fixture or an in-process mock; they never connect untrusted remotes or call paid APIs. Unresolved `${VAR}` in a remote `url`/`headers` fail closed with official typography. |
| D68 | `tool_call` MCP dispatch is wired only when `Env.MCP` is provided and the exact `mcp__<server>__<tool>` name is already in that runtime's catalog (mock or a previously validated stdio session). A catalog miss keeps official unknown-deferred typography. Oneshot / `hermes chat` do not auto-discover or spawn `mcp_servers` in this slice — auto-start would execute user-configured commands (npx/uvx/custom scripts are officially legal). `plugin__` and `connectors__` stay not-implemented. |
| D69 | P7b auto-starts already-validated stdio MCP servers on the scriptable agent path (`hermes -z`, `hermes chat -q` / non-TTY oneshot, and each non-slash line of the non-TTY `hermes chat` loop), matching official `ensure_mcp_discovery_before_agent_build(single_query=True)`: load user `mcp_servers`, skip `enabled: false`, honor `-t/--toolsets` (empty/`all`/`*` = no filter; unmatched names spawn nothing), skip HTTP/SSE without dialing, refuse suspicious or unvalidated commands with official typography, connect the rest under `mcp_single_query_discovery_timeout` (default 15s), inject `tools/list` into the Runtime catalog, and `tool_call mcp__<server>__<tool>` hits that catalog. `HERMES_SAFE_MODE` / `HERMES_IGNORE_USER_CONFIG` spawn nothing. Discovery is fail-soft: connect failures do not abort the oneshot. The official summary line (`MCP: registered N tool(s) from M server(s) (K failed: name (reason); …)`) is available on the Result for tests and must not be printed on oneshot stdout. Slash-only queries (`-z /help`) still skip discovery. Children are closed when that oneshot returns (no gateway process owns them in this port). Lazy schema-cache registration without spawn, HTTP/SSE, OAuth, plugin/portable MCP, live skills scan/injection, and curator stay not-implemented. |
| D70 | When the local `$HERMES_HOME/skills` directory and every extra search root are missing, official `build_skills_system_prompt` returns `""`. This port then falls back to the P4a checked-in snapshot so stock oneshot tests and incomplete fixtures keep bundled typography (including a `## Skills` block). If the local dir or any extra root exists, use live official typography even when the result is empty. `HERMES_SAFE_MODE` never falls back (official also returns `""`). |
| D71 | Live scan follows official `get_skill_search_roots` order: trusted project (`.hermes/skills` and `.agents/skills` under the nearest `.git` ancestor listed in `skills.trusted_project_dirs`, never when that root is `$HOME` itself) > local `$HERMES_HOME/skills` > existing `skills.create_dir` > existing `skills.external_dirs`. Untrusted project skills are not injected into the system-prompt index. The walk prunes official `EXCLUDED_SKILL_DIRS` and skill-support dirs (`references`/`templates`/`assets`/`scripts` under a skill that already has `SKILL.md`). Plugin-registered `plugin:skill` rows and plugin/hub install sources stay explicit not-implemented. |
| D72 | Offer-time gates match official typography filters: `platforms:` uses official `PLATFORM_MAP` (macos→darwin, windows→win32) against a `sys.platform`-style host string; `environments:` unknown tags fail open, with a cheap subset of official detectors (kanban env vars, docker/s6 path checks) — not the full profile kanban toolset or dispatcher-ownership path; `requires_apps:` hides the skill (official fail-closed when no `hermes_platform` declaration exists). `skills.disabled` ∪ session-platform `platform_disabled` minus essential `hermes-agent` (`platform_disabled` is keyed by `HERMES_PLATFORM` / `HERMES_SESSION_PLATFORM`, not GOOS). `metadata.hermes` conditions (`fallback_for_*`, `requires_*`, `session_platforms`) follow official `_skill_should_show`. |
| D73 | Trusted project `SKILL.md` files go through official fail-closed quarantine: a nil or missing scanner treats the skill as `dangerous` and excludes it from the index. A test hook can mark a fixture safe or caution (`caution` still loads; `dangerous` hides). Full `tools.skills_guard`, `threat_patterns`, and the project-scan cache are not ported in this slice. |
| D74 | Oneshot injection uses official `ONESHOT_SKILLS_LOAD_GUIDANCE`; interactive sessions and `skills_list` use the official long preamble (`web_search or terminal` vs `terminal` when the session tool list is known and has no `web_search`). Category typography, the `[project] ` description prefix, description clip (`skills.index_desc_limit` 60..1024, word-boundary `...`), compact `[names only]` lines, and the unloadable same-tier rename note follow official `_render_skills_index`. Catalog resolution is official (lowest tier wins; identical same-root copies pick the better rank; other same-tier clashes are ambiguous). Prompt snapshot persistence is not written. Curator and plugin/hub install stay not-implemented. `skill_view` / `skill_manage` still search only `$HERMES_HOME/skills`; listed project/create_dir/external names may not load until those tools share the same roots. |
| D75 | `skill_view` shares P7c live-scan roots (trusted project, local `$HERMES_HOME/skills`, `skills.create_dir`, `skills.external_dirs`) and official `locate_skill` precedence, including fail-closed project quarantine typography on an explicit name. Offer-time `environments:` / `requires_apps` gates are bypassed on explicit load; official `platforms:` mismatch and `skills.disabled` still refuse with official typography. Plugin-qualified `plugin:skill` names stay not-implemented. |
| D76 | `skill_manage` follows official writable-root policy, which is not the same set as `skill_view`. Creates land in `skills.create_dir` when set (and not equal to the local dir), otherwise `$HERMES_HOME/skills`. Edits/deletes/supporting-file writes use official `_find_skill` over local, create_dir, and external_dirs — trusted project dirs are omitted, so a project-only skill is not found for mutation and is not written. User-directed calls may still edit `external_dirs` (official); the curator/autonomous read-only fence is not ported because curator is not in this slice. Path fences, essential-skill delete typography, and plugin/hub install stay unchanged. |
| D77 | P8a cron store is official per-profile `$HERMES_HOME/cron/jobs.json` (`{"jobs":[...],"updated_at": iso}`, file mode 0600, dir 0700). This port implements a scriptable CRUD subset: `hermes cron` / `list`, `create`/`add`, `pause`, `resume`, `remove`/`rm`/`delete`, with official list/create/action typography under `NO_COLOR`/`TERM=dumb`. Bare `hermes cron` lists. Official enable/disable surface is pause/resume (not a separate enable verb). Resolve is official: exact job ID, then unique case-insensitive name; ambiguous names use official typography. The argparse tree is unchanged (444 `--help` goldens stay green). `cronjob` / `cronjob_manage` tools, edit, run, cancel, status, doctor, runs, incidents, notepad, and resume `--at`/`--run-now` stay explicit not-implemented (exit 70). This port does not auto-install a system crontab or launchd/systemd unit; official also does not auto-install one (operators may add `hermes cron tick` themselves). |
| D78 | Schedule parse follows official forms: interval (`30m`, `every 2h`, bare units default to 1), one-shot delay (`in 30m`), weekday/daily phrases (`every monday 9am`, `weekdays at 9am`), 5- or 6-field cron, and ISO timestamps (naive stamps use the store location). Next-run uses a controllable clock and location: intervals add minutes in UTC; one-shots honour the official 120s grace; cron expressions are computed with `github.com/robfig/cron/v3` (PLAN alternative to `croniter`) at the job/store zone. Tests pin UTC. Invalid duration/schedule typography is official. |
| D79 | Create and schedule red lines are not loosened: empty payload typography; `--no-agent` requires a script; `monitor_script` and `monitor_url` are mutually exclusive and incompatible with no-agent; `grace_minutes` is cron-kind only; a one-shot more than 120s in the past is refused; scripts must be a relative path under `$HERMES_HOME/scripts/` (absolute, `~`, drive letter, traversal, missing file, and non-regular file typography are official; CLI/tool create requires the file to exist); workdir must be an existing absolute directory (`~` is expanded; relative paths are rejected). Resume of a recurring job keeps a past `next_run_at` due rather than silently re-anchoring; one-shots and future instants recompute from now, and a past one-shot past the grace window is refused with official typography. |
| D80 | `check_gateway_lifecycle` is ported as official Branches A–D (`hermes gateway restart/stop/uninstall`, launchctl/systemctl forms anchored on a hermes-gateway label, pkill/taskkill of hermes+gateway) plus a conservative Branch E subset (command-shaped pkill/killall/taskkill of a Python interpreter image) and the official 1 MiB / regular-file / cloud-path refusals. Lookbehind uses `regexp2` so `/docs/hermes gateway restart-notes.md` prose is not blocked. Leftover official walk pieces (heredoc/data-exemption masker, profile-flag variant, token-accurate Branch E option parsing, `launchctl submit` without a hermes-gateway label, interpreter-budget script reference walk) are not claimed as complete and must not be treated as a permission to skip the ported patterns. |
| D81 | `hermes cron tick` and `Store.Tick` are a due-scan at a controllable clock. Due jobs are reported; prompts, scripts, and delivery are not executed, `next_run_at` is not advanced, and no paid or untrusted remote is contacted. Production tick typography states that execution is not implemented so official fire slots are not silently skipped. Scheduler-not-ready / gateway-liveness CLI warnings, delivery, missed-run catch-up fires, and the gateway itself are not started in this slice. |
| D82 | P8b is a read-only gateway surface: `hermes gateway status` and `hermes gateway list` plus the default `hermes status` summary. None of these start a gateway, install a systemd/launchd/Windows service, listen on a port, dial a remote, send a message, or walk OAuth. Bare `hermes gateway` (official `run`) and run/start/stop/restart/install/uninstall/setup/ensure/attach/tickets/enroll/migrate stay explicit not-implemented (exit 70) after argparse. `hermes status --full/--deep` and `hermes gateway status --deep/--full/--system` also stay exit 70: official `--deep` dials OpenRouter with the live API key and probes `127.0.0.1:18789`, and systemd `--deep` dumps journalctl. The argparse tree is unchanged (444 `--help` goldens stay green). Cron tick execution, delivery, and the `cronjob` tool are not started. |
| D83 | Gateway liveness in this slice is file-local: each profile's `gateway.pid` (bare integer or `{"pid": N}`), verified with a non-killing existence check. Status/list never unlink a stale pid file (official current-profile status may). This port does not probe port 18789, scan the process table for gateway argv, talk to systemd/launchd, or treat a multiplexer/satellite as running. systemd/launchd/Windows service typography is a leftover: without a pid file the typography is official "not running" / list "not running". |
| D84 | `hermes status` Platforms uses a file-only bundled catalog (official labels + required env, plus yaml `token`/`api_key`/`bot_token`). `platforms.<name>.enabled: false` wins over env credentials. Secret values are never copied into typography. The authenticated-provider inventory (`_authenticated_provider_names`) is not ported, so Providers prints official empty typography `none connected`. Provider is `model.provider` from config.yaml, else `auto`, with no login probe. Jobs use official `_cron_summary` against `cron/jobs.json`. |

| D85 | P8c implements official `hermes status --full` typography from local files and env only. Section order follows official `_SECTIONS` except `_render_deep`, which stays unimplemented: `hermes status --deep` and `hermes gateway status --deep/--full/--system` remain exit 70. This supersedes the D82 clause that left `--full` unimplemented. Default `hermes status` (no `--full`) is unchanged. Output never prints raw API keys, tokens, `SUDO_PASSWORD`, session keys, or journalctl dumps. The argparse tree is unchanged (444 `--help` goldens stay green). Gateway run/start/stop/restart/install/uninstall/setup/ensure/attach/tickets/enroll/migrate, OAuth, listen, webhook, and real send stay exit 70. Cron tick execution, delivery, and the `cronjob` tool stay unimplemented. |
| D86 | `--full` typography leftovers that keep the path secret-safe and honest: Environment `Python:` is `n/a (hermes-agent-go)` and `Project:` is the executable directory (injectable in tests) rather than a Python repo root or `sys.version`. API Keys use official labels/order and `redact_key` typography (`(not set)`, `***`, or `abcd...wxyz`); Anthropic is env `ANTHROPIC_API_KEY` only (no OAuth lookup). Auth Providers print official not-logged-in rows without calling `get_nous_portal_account_info` or refreshing OAuth; the Nous Tool Gateway section is omitted unless a later file-only login path exists. API-Key Providers use official configured / `not configured (run: hermes model)` typography; the official LM Studio row is omitted because it probes localhost. Auth-pool suffixes and platform home-channel IDs are leftover and not printed. Sudo is only `enabled`/`disabled`. |
| D87 | Sessions for `--full` are read-only: if `state.db` exists it is opened with `PRAGMA query_only=ON` and official `session_key` / latest `started_at` / `ended_at IS NULL` counting; `store.Open` is never used (it would migrate/create the DB). Missing DB falls back to `sessions/sessions.json` (private `_` keys ignored; parse errors use official `(error reading sessions file)` typography). Empty typography is `Active: 0`. Service typography may use a read-only unit/plist existence check (`$XDG_CONFIG_HOME/systemd/user` or account LaunchAgents) for official `installed but stopped` / Manager `systemd (user)` or `launchd`; this slice never calls `systemctl`/`launchctl` or dumps logs, and never reports `Running` from a supervisor query. Tests pin `HERMES_HOME` and `XDG_CONFIG_HOME` so host units are not visible. |

| D88 | P9a is a local, file-only subset of official model/provider resolution on the existing `chat_completions` path. A bundled catalog (OpenRouter, DeepSeek, Gemini, Anthropic, custom/local aliases, and OAuth classification entries) is compiled from the v0.23.6 plugin/overlay registrations and does not fetch models.dev, balances, or `/models`. `hermes -z` / `chat -q` uses this resolver. OAuth providers (nous, openai-codex, qwen-oauth, xai-oauth, minimax-oauth, vertex) return explicit not-implemented typography (exit 70) and never pretend a login. Credential pools, fallback-chain walks, and live provider probes are not started. The argparse tree is unchanged (444 `--help` goldens stay green). |
| D89 | Provider request is official: `--provider`, then `model.provider`, then `HERMES_INFERENCE_PROVIDER`, else `auto`. Typed `openai` follows official `expand_direct_api_alias` (custom + `OPENAI_BASE_URL`, else `https://api.openai.com/v1`) and is not aliased to OpenRouter at runtime. Auto/OpenRouter base URL precedence is official: `--base-url`, `CUSTOM_BASE_URL`, a trusted `model.base_url`, `OPENROUTER_BASE_URL`, then `https://openrouter.ai/api/v1`. `OPENAI_BASE_URL` is not the auto endpoint (it only binds `OPENAI_API_KEY` to that origin). Keys prefer `$HERMES_HOME/.env` over a process export (`get_env_value_prefer_dotenv`). `OPENAI_API_KEY` / `OPENROUTER_API_KEY` are host-gated and are never sent to an unrelated origin. A named API-key provider with no usable secret uses official typography `No usable credentials found for provider '{id}'. Set {ENV}…`. Auto/OpenRouter with no key uses official `No LLM provider configured. Run `hermes model` …`. Local aliases (ollama, vllm, …) with no endpoint use official `missing_base_url` typography and do not fall through to OpenRouter. |
| D90 | Request sending stays on OpenAI-compatible `chat_completions` (`{base}/chat/completions`, `Authorization: Bearer`, official OpenRouter `HTTP-Referer` / `X-Title`). Success paths use mock HTTP only. Official `api.openai.com` mandates `codex_responses`; Gemini uses a native client; Anthropic is `anthropic_messages` — those resolve credentials locally but refuse to send (exit 70) rather than post a chat-completions body to the wrong wire. An unknown `--provider` is a hard error (`Unknown provider '{name}'. Check 'hermes model' for available providers.`) instead of a silent OpenRouter fallback, because this port has no models.dev catalog and must not dial a typo to a live aggregator. |
| D91 | P9b implements the official `anthropic_messages` local API-key path on mock HTTP and wires it into the existing oneshot / tool loop, so an Anthropic config no longer exits 70 for an unimplemented protocol. This supersedes the D90 clause that Anthropic credentials resolve but refuse to send. The client posts to `{base}/v1/messages` after stripping a trailing `/v1` (default base `https://api.anthropic.com`). Auth is `x-api-key` only — never `Authorization: Bearer` for API-key style. Headers are official `anthropic-version: 2023-06-01` and `anthropic-beta: interleaved-thinking-2025-05-14,fine-grained-tool-streaming-2025-05-14`. Requests default to `"stream": true` (official `prefer_stream=True`) with a JSON `messages.create()` fallback when `Content-Type` is `application/json`. Default `max_tokens` is the transport `build_kwargs` value 16384 (not the 128000 unknown-model output ceiling). Tools use official `{name, description, input_schema}` (not OpenAI `function.parameters`). Model names go through official `normalize_model_name` (strip `anthropic/`, Claude dots→hyphens). Success paths use mock HTTP only and never dial api.anthropic.com. |
| D92 | Official Anthropic OAuth/setup token shapes are refused with exit 70 typography (`anthropic OAuth credentials: not implemented yet…`) and are never sent as `x-api-key` or treated as a completed login. Classification follows official `_is_oauth_token`: empty and console families `sk-ant-api*` / `sk-ant-usr*` / `sk-ant-svc*` / `sk-ant-admin*` are API keys; other `sk-ant-` / `eyJ` / `cc-` values are OAuth. Obviously-fake `TESTONLY-…` fixtures are not classified as OAuth. Missing-key typography stays the official P9a Resolve line `No usable credentials found for provider 'anthropic'. Set ANTHROPIC_API_KEY.` HTTP errors report status plus a short body and must not echo secrets. |
| D93 | Message conversion is the oneshot subset: last system string becomes the `system` param; user text (empty → `(empty message)`); assistant text plus OpenAI-shaped `tool_calls` become `tool_use` blocks (id sanitized to `[a-zA-Z0-9_-]`, empty → `tool_0`); tool role becomes a user `tool_result` (consecutive results merge; empty → `(no output)`); consecutive same roles merge; orphaned tool blocks are stripped; a leading user turn is ensured with `(empty)`. Leftover this slice and not claimed: thinking signatures, `cache_control`, images, OAuth `mcp__` tool-name transforms, Claude Code identity, adaptive thinking kwargs, Fast mode, 1M-context beta, and Azure/MiniMax/Kimi/Bedrock/Vertex/OpenCode/Nous-portal specials. |
| D94 | Official Anthropic has no `ANTHROPIC_BASE_URL` catalog env. This port's root argparse (the 444 `--help` goldens) does not expose `--base-url` / `--api-key` (those live on the official chat parser). Tests pin a mock endpoint via official `model.base_url` when the requested provider matches `model.provider`. The argparse tree is unchanged. |
| D95 | `RunLoop` takes a `Completer` interface implemented by both `chatcompletions.Client` and `anthropicmessages.Client`, so the existing tool loop can refill OpenAI-shaped messages after Anthropic responses are normalized (`end_turn`/`stop_sequence`→`stop`, `tool_use`→`tool_calls`, `max_tokens`/`model_context_window_exceeded`→`length`, `refusal`→`content_filter`; text parts joined with `\n`; thinking is not oneshot final text). A typed-nil `*chatcompletions.Client` must not be stored in a `Completer` interface (a nil interface check would miss it). |
| D96 | Gemini native request shape, official OpenAI Responses (`codex_responses` / `api.openai.com`), OAuth login flows, portal account fetch, and models.dev / balance / `/models` probes stay explicitly unimplemented (exit 70) and must not be dialed. P9b does not implement those slices. |
| D97 | P9c implements the official Gemini native `generateContent` / `streamGenerateContent` local API-key path on mock HTTP and wires it into the existing oneshot / tool loop via `Completer`, so a Gemini config no longer exits 70 for an unimplemented protocol. This supersedes the D90 / D96 clauses that Gemini credentials resolve but refuse to send. Auth is official `x-goog-api-key` only — never `Authorization: Bearer` and never a `key=` query parameter. The official agent `_should_stream` default is true, so requests go to `{normalized_base}/models/{bare}:streamGenerateContent?alt=sse`; a JSON `generateContent` body is accepted as a fallback when `Content-Type` is `application/json`. Base URLs go through official `normalize_gemini_base_url` (guarantee a version segment; default `https://generativelanguage.googleapis.com/v1beta`). Model ids go through official `bare_gemini_model_id` (strip `google/` / `gemini/`) and live in the URL, not the JSON body. Default `maxOutputTokens` is the published ceiling 65535 when thinking needs headroom or no cap is set. Tools use official `{functionDeclarations}` with `parametersJsonSchema` on a `/v1beta` base (root `$schema` dropped) and the lossy `parameters` subset otherwise. The catalog now includes official `GEMINI_BASE_URL`. Success paths use mock HTTP only and never dial generativelanguage.googleapis.com. |
| D98 | Official `auto` routing would use the Interactions API for Gemini 3+ (and `gemini-*-latest`) on the AI Studio host. That wire is leftover this slice. P9c always speaks `generateContent` / `streamGenerateContent`, which is official for Gemini 2.x, Gemma, Vertex express / proxy bases, and an explicit `providers.gemini.gemini_api: generate_content`. Contrast tests use `gemini-2.5-flash` so official routing matches this wire. A Gemini 3 model on this port also uses generateContent until Interactions is ported. |
| D99 | Message conversion is the oneshot subset: system text becomes `systemInstruction`; user/model contents; assistant `tool_calls` become `functionCall` parts (Gemini 3+ include ids; 2.x omit them) with `thoughtSignature` `skip_thought_signature_validator` when none is replayed; tool role becomes a user `functionResponse` (`response` is a parsed object or `{output: text}`); adjacent same-role contents merge, with the official interrupted-response placeholder between a functionResponse turn and a following human user turn. Leftover this slice and not claimed: the Interactions API, long-decode hops / `continuationToken`, thought-signature replay beyond the skip sentinel, images / multimodal parts, full `parametersJsonSchema` `$ref` inlining, free-tier / Standard-key / wrong-surface HTTP guidance, `probe_gemini_tier`, `AQ.` key-surface routing, Vertex OAuth, and an `/openai` compatibility base. |
| D100 | Oneshot missing-key typography stays the official P9a Resolve line `No usable credentials found for provider 'gemini'. Set GOOGLE_API_KEY, GEMINI_API_KEY.` The native client's longer `MISSING_KEY_ERROR` is used only if `Complete` is reached without a key (and must not dial). HTTP errors use official `Gemini HTTP {status} ({status}): {message}` (or `Gemini returned HTTP {status}:` plus a short body) and must not echo secrets. `User-Agent` / `X-Goog-Api-Client` use this port's `hermes-agent-go/0.23.6` (official product string is `hermes-agent/{version}`); tests do not require the official product token. |
| D101 | P9d implements the official OpenAI Responses (`codex_responses`) local API-key path on mock HTTP and wires it into the existing oneshot / tool loop via `Completer`, so an official `api.openai.com` runtime no longer exits 70 for an unimplemented protocol. This supersedes the D90 / D96 clauses that official OpenAI host credentials resolve but refuse to send. Auth is `Authorization: Bearer` (never a query key). Official `_should_stream` is true, so the body carries `"stream": true` to `{base}/responses` (`https://api.openai.com/v1` → `/v1/responses`); a JSON completed-response body is accepted when `Content-Type` is `application/json`. Request subset: `model`, `instructions` (leading system, else official DEFAULT_AGENT_IDENTITY), `input` items, `store: false`, tools as `{type:function, name, description, strict, parameters}` with `tool_choice: auto` and `parallel_tool_calls: true`. Official `openai_model_rejects_reasoning` omits the `reasoning` key for gpt-3.5 / gpt-4 (non-digit) / chatgpt-* ids (gpt-4o included); other models send `{effort, summary: auto}` plus `include: ["reasoning.encrypted_content"]` when effort is not `none`. Success paths use mock HTTP only and never dial api.openai.com. |
| D102 | Official OpenAI host without a usable key must not be given the `no-key-required` placeholder and must not be dialed. Oneshot typography is `No usable credentials found for provider 'openai'. Set OPENAI_API_KEY.` (`no-key-required` remains only for non-official custom/local servers). A proxy `OPENAI_BASE_URL` whose host is not exactly `api.openai.com` stays `chat_completions` (D89). `openai-codex` OAuth, portal account fetch, models.dev / balance / `/models`, and Gemini Interactions stay explicitly unimplemented (exit 70) and must not pretend a login. |
| D103 | Message conversion is the oneshot subset of official `_chat_messages_to_responses_input` on the generic api.openai.com wire: user/assistant `message` items use string content (typed `input_text`/`output_text` parts are a Codex-backend quirk); assistant `tool_calls` become `function_call` (`call_id` clamped to 64 chars); tool role becomes `function_call_output`. Finish reasons follow official `_STOP_REASON_MAP` (`completed`/`failed`/`cancelled`→`stop`, `incomplete`→`length`, `content_filter` from `incomplete_details.reason`) and `tool_calls` when a function_call is present. Leftover this slice and not claimed: ChatGPT Codex backend headers / zstd / Harmony sanitization, encrypted-reasoning replay and `all_turns`, native compaction / `prompt_cache_key`, Azure/Foundry/xAI/OpenCode/Astra specials, developer-instruction prepend for GPT-6.2+, leaked-tool-call recovery, and `model.openai_runtime=codex_app_server`. CLI success paths cannot pin a mock onto the official hostname (host-mandated mode), so the tool loop is proven on `RunLoop` + the Responses client against httptest; oneshot is wired and typography is proven through the CLI. |
| D104 | P10a does not start `hermes serve` / `hermes dashboard` (including on 127.0.0.1), does not bind a non-loopback address, does not install a system service, and does not scan or kill the process table. `--status` and `--stop` are official typography for the empty case (`No hermes dashboard or serve processes running.` / `No hermes dashboard processes running for this profile.`, exit 0). Official `--status` process-table / ledger / port-probe listing and `--stop` SIGTERM are leftover. `--ssh-session-token-file` with `--status`/`--stop` keeps official `cannot be used with --status or --stop` typography (exit 1). `--insecure` remains the official no-op. `dashboard password`, `dashboard register` (portal OAuth), and serve/dashboard start stay exit 70. Official GET `/api/health` typography is proven only on a test listener bound to 127.0.0.1 and torn down after the test: `{ok, version, displayVersion, commit, auth_required}` with `version`/`displayVersion` = this port's targeted release and `commit` = this binary's build commit (not the official hermes-agent SHA), `auth_required` false until dashboard auth exists. TS frontends (TUI, desktop, web dashboard) are not rewritten; the Go binary is the compatible backend. |
| D105 | P10a ACP is the official scriptable slice of `acp_adapter` on agent-client-protocol 0.9.0 (`PROTOCOL_VERSION` 1, newline-delimited JSON-RPC 2.0 over stdio). `hermes acp --version` prints official `derived_version` (`0.23.6`); `--check` prints `Hermes ACP check OK`. Bare `hermes acp` serves only `initialize` typography: `agentInfo.name` is official `hermes-agent`, `loadSession` + `promptCapabilities.image` + unset-excluded `sessionCapabilities` `{fork,list,resume}` empty objects, and the always-advertised `hermes-setup` terminal auth method (`type=terminal`, `args=["--setup"]`). Provider-runtime auth methods, `authenticate`, `session/*`, and editor session/prompt work are leftover; unknown methods including official liveness probes (`ping`/`health`/`healthcheck`) return JSON-RPC `-32601` `Method not found` with `data.method`. `--setup` and `--setup-browser` stay exit 70. OAuth (including openai-codex), portal, models.dev, and Gemini Interactions stay unimplemented and must not pretend a login. |
| D106 | P10b `hermes serve` may start only on official loopback hosts (`localhost`, `127.0.0.1`, `::1`), default `127.0.0.1`, `--port 0` allowed. Non-loopback `--host` (including `0.0.0.0`) stays exit 70 and never binds. `--insecure` remains the official no-op and does not enable a public bind. `hermes dashboard` start (SPA) stays exit 70. The process is shut down on SIGINT/SIGTERM, `hermes serve --stop` against this port's file-local `$HERMES_HOME/serve-backend.json` record (no process-table scan, no killing pids this port did not record), or a test interrupt; the record is removed on exit and does not store the session token. A second start in the same home attaches with official already-running typography instead of binding again. Official stdout sentinels (`HERMES_BACKEND_READY` / `HERMES_DASHBOARD_READY`) and `  Hermes backend listening on {host}:{port}` are written after bind; `HERMES_DESKTOP_READY_FILE` is honored. |
| D107 | P10b HTTP surface is official `GET /api/health` and `GET /api/status` (public, no token) plus token-gated `GET /api/host/identity` and `GET /api/health/idle`. Loopback `auth_required` is false. The session token comes from official `HERMES_DASHBOARD_SESSION_TOKEN` (`file:` path or value) or is minted per process and is accepted on `X-Hermes-Session-Token` or `Authorization: Bearer`; missing/wrong tokens return official `401 {"detail":"Unauthorized"}` and are never logged or printed. Tests use `TESTONLY-…` fixtures. `/api/status` is the official public liveness subset for a standalone serve with no messaging gateway (gateway stopped / `gateway_mode` `none` / `overall` degraded; loopback also includes `hermes_home` / paths; no secrets, no portal, no OAuth providers). `commit` on `/api/health` stays this binary's build SHA (D104). Idle proof for this health-only process is `idle: true` (no agent turns or human-input ledgers); `POST /api/health/retirement` and the rest of `web_routers` stay unimplemented. |
| D108 | P10c implements official ACP 0.9.0 `session/list` as a read-only catalog of persisted sessions (no `session/new`, no in-memory sessions, no model dial, no network listen). Listing reads `$HERMES_HOME/state.db` with `OpenReadOnly` and must not create or migrate the file; a missing or unreadable store is an empty page. Official filters: `source='acp'` or `source='local'` + `created_source='acp'`, `message_count >= 1`, not archived/hidden, official child visibility, cap 1000 then pages of 50. `cwd` is the column else `model_config.cwd` else `.`, compared via realpath when the path exists. Title is official `_build_session_title` (title, else preview, else cwd leaf, else `New thread`). `updatedAt` is official `_format_updated_at` ISO-8601 UTC (`+00:00`, microseconds when fractional). Cursor is a `sessionId`; unknown cursor yields an empty page, never the full list; `nextCursor` is unset when there is no further page. `session/prompt`, `session/new`, `session/load`, `session/resume`, `session/fork`, `authenticate`, and `--setup` stay `-32601` or exit 70 and must not start a model turn. |
| D109 | P10d implements the official v0.23.6 `tui_gateway` stdio JSON-RPC handshake only (`internal/tuigateway`). On connect the server writes one `event` notification `gateway.ready` with `change_events=true`, a process-local `replay_epoch` (`uuid4().hex`), and a fail-soft empty `skin` (`{}`, the official skin-engine failure path) until a later slice dumps the real default palette. `heartbeat` and `session_authority` stay unset on stdio. After ready, this slice answers `ping` (`{"pong":true}`), `gateway.capabilities` (`per_session_exclusive_submit=true`, from official `PER_SESSION_EXCLUSIVE_SUBMIT`, not config), and `client.capabilities` (official sorted `SERVER_REQUESTS`, `declines_not_shown=true`, `canonical_clarify_batch=true`, `client_activity=false` on stdio which has no presence). Unknown methods including `prompt.submit` stay official `-32601` typography (`unknown method: {method} — not available on this Hermes backend`). Extra keys on known handshake methods stay official `4000` typography. Parse errors are `-32700` `parse error`; invalid requests use official `-32600`/`-32602` text. Official product no longer launches this sidecar via argparse (`python -m tui_gateway.entry` / in-process `/api/ws`); this slice is therefore library+test driven and does not add a `hermes tui_gateway` subcommand, so the 444 `--help` goldens stay intact. No listen, no model dial, no OAuth, no SPA, no ACP `session/new` or `session/prompt`. |
| D110 | P10e mounts the P10d tui_gateway handshake on loopback `hermes serve` `GET /api/ws` (official path, not a public `PUBLIC_API_PATHS` entry). Loopback auth is official `?token=` compared to the process session token (constant-time); missing or wrong token closes with official `4401` after the upgrade (not REST `401 {"detail":"Unauthorized"}`, which is the HTTP identity/idle typography). Host/origin/peer failures close `4403` with official rules (missing Origin is allowed; `file:`/`app:` origins are trusted; a foreign http(s) Origin is refused; loopback Host aliases are accepted). The first frame is official WS `gateway.ready`: `change_events=true`, `heartbeat=true`, process `replay_epoch`, fail-soft `skin: {}`. `session_authority` stays unset because this serve has no `session_authority` attached (official omits it when `_authority_connection` is None) — it is not invented as true. The socket reuses the handshake methods plus official WS-only inline `gateway.ping` → `{"ok":true}` and `client.capabilities.client_activity=true` (WSTransport has presence). `prompt.submit` and other leftover methods stay `-32601`. Tickets, subprotocols, OAuth, native grants, header tokens on this socket, default skin typography, and ACP `session/new` stay unimplemented. HTTP/WS bind remains 127.0.0.1; Close cancels in-flight sockets so tests leave no process. |
| D111 | P10f implements official ACP 0.9.0 `session/new` as an in-memory session only: `sessionId` is `uuid4()`, `modes` is official `default` / `accept_edits` / `dont_ask` typography, and `models` / `_meta` are omitted when official would pass `None` (no configured model; provenance is None because the row does not exist). Official `_persist` leaves empty editor probes ephemeral (`if not state.history: return` before `sessions.create`), so this slice must not create or write `$HERMES_HOME/state.db`. Official `session/list` still requires in-memory history or catalog `message_count >= 1` (plus source/visibility filters); a freshly created session is therefore not listed, and this slice must not loosen those filters to make it appear. `mcpServers` is accepted and ignored (no MCP dial). No AIAgent/model turn, no `session/update` command advertisement, no git probe. `session/prompt`, `load`, `resume`, `fork`, `authenticate`, and `--setup` stay `-32601` or exit 70. |
| D112 | P10g implements official ACP 0.9.0 `session/load` without an AIAgent or MCP dial. A `source=acp` row is restored from local `$HERMES_HOME/state.db` (memory first); `local`+`created_source=acp` stays listable but is not restored, matching official `_restore`. Request `cwd` is applied in memory only — official `update_cwd` persist, git probe, and ended-row reopen are leftover. Official `load_session` returns `None` for a missing session; `agent-client-protocol==0.9.0` serializes that as empty success `result={}`, not JSON-RPC `-32002` or `-32601`, and this slice follows that v0.23.6 typography rather than later-spec `-32002`. A successful load returns official `LoadSessionResponse` fields (`modes`; `models` omitted when the model is empty; `_meta.hermes.sessionProvenance` when a row exists, with a null `parentHermesSessionId` omitted). User/assistant text is replayed as `session/update` notifications before the result; tool-call / thought / content_refused / compaction replay is leftover. Official `session/list` filters are unchanged. `session/resume` and `session/fork` stay `-32601` because official missing-resume creates a new AIAgent and fork always builds one. `authenticate` and `--setup` stay unimplemented. |
| D113 | P10h replaces the P10d/P10e fail-soft empty `skin: {}` on `gateway.ready` (stdio `tui_gateway` and loopback `/api/ws`) with official v0.23.6 `tui_gateway.change_watcher.skin_payload()` typography for the built-in `default` skin (empty config / unset `display.skin`): `name`, `colors` (28 keys), `light_colors` (25 keys), empty `dark_colors` object, `branding`, empty `banner_logo`/`banner_hero`/`customCSS`, `tool_prefix` `┊`, and `help_header` (duplicated from branding, as official does). Engine-internal fields (`spinner`, `description`, `tool_emojis`) are not invented onto the wire. A broken payload still fails soft to official `{}`. Theme switching, `display.skin` overrides, and user `skins/*.yaml` stay leftover this slice. No model dial, no public bind. |
| D114 | P10i completes no-model official ACP `session/load` side effects and replay typography. A persisted `source=acp` row is reopened by clearing `ended_at`/`end_reason` (official `sessions.reopen` core; queue-row retirement, legacy `_reset_from` freezing, and auto-archive unarchive stay leftover). Official `update_cwd` writes the `cwd` column, claims `git_metadata_generation`, and merges `model_config.cwd`. The official git probe is local-only (`branch --show-current` / `rev-parse --short HEAD` / `--show-toplevel` / `--git-common-dir`, never fetch/push/ls-remote) under a network-disabled env (`GIT_TERMINAL_PROMPT=0`, `GIT_NO_LAZY_FETCH=1`, isolated config); this slice runs it synchronously (no leftover daemon thread) and publishes only while the generation is current. History replay follows official `_history_replay_updates`: user/assistant text, `content_refused` ask+notice, assistant thoughts, tool start (`tool_call`) / complete (`tool_call_update`), and compaction `_meta` (`compactionSummary` / `containsCompactionSummary`). Display reads use official active-or-compacted rows (full display-identity dedup leftover). `session/resume` and `session/fork` stay `-32601` because official paths construct an AIAgent. Empty in-memory `session/new` probes still do not create `state.db`. |
| D115 | P10j finishes official v0.23.6 `sessions.reopen` write paths and DISPLAY identity dedup for no-model ACP `session/load`. Reopen order is official: retire never-drained `role=user` rows whose `display_metadata._queued_prompt` is set (`active=0`, rows kept, counters unchanged), freeze markerless same-`session_key` children as `model_config._reset_from` under official `_RESET_END_REASONS` / `_legacy_reset_child_sql` (guard is parent `started_at`, not current `ended_at`; branch/delegate/tool/early children are left alone), clear `ended_at`/`end_reason`, then `_unarchive_auto_archived_lineage` (compression-continuation lineage CTE; a manual `archived=1 AND auto_archived=0` row blocks the whole lineage). `ListDisplayMessages` follows official `_dedupe_display_generations`: skip later tool copies of an archived original (same session/`message_uid`/timestamp, earlier `display_order`), one representative per logical display key (live preferred, then newest), hide a message whose newest copy is removed, fold a compaction summary carrier onto its first `message_uid`, order by first-row id. User-handoff live-view rewriting, in-flight restatement folding, and persisting `display_order`/`display_identity` stay leftover. History replay also emits official `todo` start/complete content wrappers and a `sessionUpdate=plan` re-emission (`priority=medium`, cancelled maps to `completed` with a `[cancelled] ` prefix). General `build_tool_preview` titles and the rest of the polished-tool start/complete formatters stay leftover. `session/resume` and `session/fork` stay `-32601` because official paths construct an AIAgent. No invented fields or error codes. |
| D116 | P10k ports official v0.23.6 ACP polished-tool typography for no-model `session/load` replay: `build_tool_title` is `<name>: <preview>` with official `build_tool_preview` (max_len=80, English locale copy from D58), including shell command summarization, read_file basename/line labels, and the official per-tool preview builders. Start/complete content follows official `_START_CONTENT_BUILDERS` / `_COMPLETION_FORMATTERS` (terminal `$ command`, read_file fenced body and locations, write_file/patch approval-prep text, web_search/web_extract, todo already shipped in P10j, and the other curated formatters). Tools without a start builder keep the official polished fallback (indent-2 args JSON, no `rawInput`) or the unknown-tool echo (`rawInput` plus args JSON). Start events always include official `locations` (empty list when there is no `path`). `web_extract` success stays compact (no complete content); errors use official failed typography. Browser `redact_sensitive_text` on `browser_type`/`browser_exec` previews, user-handoff live-view rewriting, in-flight restatement folding, and persisting `display_order`/`display_identity` stay leftover. `session/resume` and `session/fork` stay `-32601` because official paths construct an AIAgent. No invented fields. |
| D117 | P10l finishes official v0.23.6 DISPLAY identity leftovers for no-model ACP `session/load`. User-handoff carriers use official `split_user_originated_turn` so the dedupe key is the live-view content (a composite handoff+ask collapses with a later typed copy; the live/newest row is the representative). In-flight restatements fold onto the request they repeat (`restates_inflight_request`, same `message_uid` / absorbed uids). Durable `display_identity` is official `sha256(repr(key))` (Python-compatible tuple typography) and `_ensure_display_order` writes `display_order`/`display_identity` on writable stores when any DISPLAY row is missing a slot; read-only catalogs never write. ACP user replay applies official `_without_replay_frame` so a folded restatement is shown as typed; standalone assistant compaction summaries are unchanged. Browser `redact_sensitive_text` and `resume`/`fork`/`session/prompt` stay leftover (`-32601` for the AIAgent methods). No invented fields. |
| D118 | P10m wires official v0.23.6 `redact_tool_args_for_display` onto `build_tool_preview` / `build_tool_title` (and therefore ACP `session/load` titles). `browser_type` text uses `redact_sensitive_text(..., force=True)` typography (head/tail prefix masks). `browser_exec` code first runs official `mask_typed_browser_text` (typed values become `***`; AST walk with raw-text fallback when parse or the walk cannot finish) and then the same force typography. The P5b file-read path is unchanged (non-reusable `«redacted:…»` sentinels and existing URL-userinfo typography). Remaining official force-only pattern passes (phone, form body, discord, basic-pair, etc.) stay leftover and are not invented. Official ACP start content / unknown-tool `rawInput` still echo stored args, as upstream does. Fixtures are obviously fake `TESTONLY-…` values. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D119 | P10n mounts official v0.23.6 GET `/api/sessions` (web_routers.sessions `list_router`) on the existing loopback-only `hermes serve`. The path is token-gated like upstream (`PUBLIC_API_PATHS` does not include it; 401 `{"detail":"Unauthorized"}`; fixtures use `TESTONLY` tokens). Missing or empty `state.db` is official 503 typography and does not create the file. Query typography matches official 400 for `archived`/`order` and FastAPI `ge`/`le` 422 for `limit`/`offset`. Default listing uses official exclude-archived, exclude-hidden, child-visibility, compact rows (no `system_prompt`/`model_config`), bool `archived`/`pinned`, `preview`/`last_active`/`unread`/`is_active`/`profile`/`is_default_profile`, and `{sessions,total,limit,offset,storage}`. POST stays 405 (no model path). Leftover: compression-tip projection, `sessions.show_subagents`, `?profile=` other homes, GET `/api/config*`, search/detail/stats, and the rest of web_routers. Existing `/api/health`, `/api/status`, `/api/host/identity`, `/api/health/idle`, `/api/ws` are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D120 | P10o mounts official v0.23.6 public GET `/api/config/defaults` and GET `/api/config/schema` (web_routers.config_env; both are in `PUBLIC_API_PATHS`) on the existing loopback-only `hermes serve`. No token is required; a token is accepted. The defaults body is official `DEFAULT_CONFIG` (101 keys including `_config_version`, same values and key order as shipped `internal/config/default_config.json`). The schema body is official `{fields, category_order}`: 929 fields from `CONFIG_SCHEMA` (`model` then virtual `model_context_length`), `_CATEGORY_ORDER` typography, and a frozen `timezone.options` snapshot of `zoneinfo.available_timezones()` taken when exporting the v0.23.6 goldens (not re-scanned per request). JSON typography is Starlette-compact (`separators=(",", ":")`, `ensure_ascii=False`, no HTML escape — official `<provider>` stays literal). POST/PUT stay 405 (no config writes, no model). Leftover: token-gated GET `/api/config` (redaction typography), `?profile=` schema overlay, dynamic tts/stt/memory/terminal plugin options, GET `/api/sessions/{id}`, and the rest of web_routers. Existing health/status/identity/idle/ws/sessions routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D121 | P10p mounts official v0.23.6 token-gated GET `/api/config` (web_routers.config_env.get_config; not in `PUBLIC_API_PATHS`) on the existing loopback-only `hermes serve`. 401 typography is `{"detail":"Unauthorized"}` for a missing or wrong token; fixtures use `TESTONLY` tokens and values and tests do not print bodies that may contain them. The handler matches official `_normalize_config_for_web` (flatten dict `model`, append virtual `model_context_length`) and strips top-level `_` keys (so `_config_version` is not returned). Default `include_defaults=true` is `load_config()` (defaults + user yaml, canonicalize, `${VAR}` expand); `include_defaults=false` is official `read_raw_config()` typography (no defaults, no expansion; missing/unparseable is fail-open `{}` plus the virtual field). Invalid `include_defaults` is 422 `bool_parsing`. Official GET does **not** apply `redact_config_value` / `mask_secret` — a dashboard PUT round-trip sends this body back — so this path does not invent redaction. `?profile=` none/empty/`current` is the process `HERMES_HOME`; serving another profile's home is leftover (unknown names 404 `Profile '<name>' does not exist.` without reading `~/.hermes`). POST/PUT stay 405 after the token gate. Existing health/status/identity/idle/ws/sessions and public defaults/schema routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D122 | P10q mounts official v0.23.6 token-gated GET `/api/sessions/{session_id}` (web_routers.sessions.manage_router.get_session_detail) on the existing loopback-only `hermes serve`. 401 typography is `{"detail":"Unauthorized"}` (token is checked before the store gate). Missing or empty `state.db` is the same official 503 typography as the list and does not create the file. A missing or ambiguous prefix is 404 `{"detail":"Session not found"}`; a unique prefix resolves like official `resolve_id`. The body is official `as_session_row()` typography: all 66 `SESSION_ROW_COLUMNS` in table order (including `system_prompt` and stored-text `model_config`), flags as `0`/`1` ints (not the list endpoint's JSON booleans), then `_reset_from`/`_branched_from` when the config markers are set, then `profile` and `is_default_profile`. List-only fields (`preview`, `unread`, `is_active`, `last_active`) are not invented. Cron `scheduler_owned` / `cron_job_id` stamping is leftover. `?profile=` none/empty/`current` is the process home; other names 404 without reading `~/.hermes`. POST/PUT/PATCH/DELETE stay 405 after the token gate. Existing list, health/status/identity/idle/ws, and config routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D123 | P10r mounts official v0.23.6 token-gated GET `/api/sessions/search` (web_routers.sessions.search_router) as its own literal path on the existing loopback-only `hermes serve`, so it is not taken as `GET /api/sessions/{id}`. 401 typography is `{"detail":"Unauthorized"}`. An empty/whitespace `q` returns official `{"results":[]}` without opening or creating `state.db`. A non-empty `q` on a missing/empty store is the same official 503 typography as the list and does not create the file. `limit` defaults to 20, is capped 1..100 (`0` becomes 20, matching `limit or 20`), and a non-integer is 422 `int_parsing` (there is no official `ge`/`le` Query). Results are `{results}`: ID matches first (exact, then prefix, then substring), then FTS5 content hits with official `snippet(..., '>>>', '<<<', '...', 40)` typography, then a title supplement; lineages are deduped and stamped with `session_id`/`lineage_root`/`profile`/`is_default_profile` plus the official summary fields (`archived` is a bool, unlike the detail 0/1 ints). Leftover: official CJK/trigram/OR-relaxed/unindexed-gap FTS routes, compression-chain id_query CTE, `GET /api/sessions/stats`, and other-profile `?profile=`. POST stays 405. Existing list/detail/health/status/identity/idle/ws/config routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D124 | P10s mounts official v0.23.6 token-gated GET `/api/sessions/stats` (web_routers.sessions.manage_router.get_session_stats) as its own literal path on the existing loopback-only `hermes serve`, so it is not taken as `GET /api/sessions/{id}` or `/search`. 401 typography is `{"detail":"Unauthorized"}` (token is checked before the store gate). Missing or empty `state.db` is the same official 503 typography as the list and does not create the file. The body is official `{total, active_store, archived, messages, by_source}`: session counts use `exclude_children=True` (compression continuations and sub-agent runs omitted; branch/reset children stay) so they pair with the listing (#54298); `total` includes archived, `active_store` excludes archived, `archived` is `archived_only`; hidden rows are included (official count WHERE has no hidden clause). `messages` is `COUNT(*)` over the messages table (every physical row). `by_source` is `GROUP BY COALESCE(NULLIF(source, ''), 'cli') ORDER BY count DESC`. Local reset-lineage `exclude_superseded_segments` is leftover. POST stays 405. Existing list/detail/search/health/status/identity/idle/ws/config routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D125 | P10t mounts official v0.23.6 token-gated GET `/api/sessions/{session_id}/messages` (web_routers.sessions.manage_router.get_session_messages) on the existing loopback-only `hermes serve`. 401 typography is `{"detail":"Unauthorized"}` (token is checked before the store gate). Missing or empty `state.db` is the same official 503 typography as the list and does not create the file. Unknown or ambiguous ids are 404 `"Session not found"`. Query typography: `limit` is optional `ge=0` with no `le` (values above 500 are capped, not rejected; omitted default is 500); `offset` is `ge=0`; invalid ints are 422 `int_parsing`/`greater_than_equal`; `order` must be omitted, `oldest`, or `latest` else 400 `"order must be one of: oldest, latest"`; `include_compacted`/`inline_images` use official bool parsing (422 `bool_parsing`). Default page is the latest 500 active rows in chronological order; an explicit `limit` without `order` is `oldest`. The body is official `{session_id, profile, messages, pagination:{limit,offset,order,returned}}`. Each message is `as_wire_row()` (66-key table order plus `_compressed_summary` only when true; `observed`/`active`/`compacted` as 0/1 ints; `content`/`tool_calls`/`display_metadata` decoded). The id is resolved then redirected to the resume tip, and the transcript includes the compression lineage (`include_ancestors=True`, #51058). Default view hides compacted/rewind rows; `include_compacted=true` is the DISPLAY set (active or compacted, never rewind). POST stays 405. Leftover: `_project_for_display` (compaction `display_content`, untyped scaffold `hidden`, `inline_images=false` coerce, failed-turn kinds, history commentary), GET `/api/sessions/{id}/timeline`, GET `/api/sessions/{id}/messages/around`, other-profile `?profile=`, and local reset-lineage `exclude_superseded_segments`. Existing list/detail/search/stats/health/status/identity/idle/ws/config routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D126 | P10u mounts official v0.23.6 token-gated GET `/api/sessions/{session_id}/timeline` (web_routers.sessions.manage_router.get_session_timeline) on the existing loopback-only `hermes serve`. 401 typography is `{"detail":"Unauthorized"}` (token is checked before the store gate). Missing or empty `state.db` is the same official 503 typography as the list and does not create the file. Unknown ids, unique prefixes (official jump addresses are exact ids, never title/prefix guesses), and a resume tip whose `profile_name` is neither NULL nor the serving profile are 404 `"Session not found"`. Query typography: `limit` defaults to 500 and is `ge=1, le=500` (0/501 are 422, not capped); `after_row_id` defaults to 0 and is `ge=0`. The body is official `{session_id, profile, entries, pagination:{limit,after_row_id,returned,total,has_more,next_cursor}}`. Each entry is `{row_id, preview, timestamp}`: user prompts from the DISPLAY set (active or compacted, never rewind), whitespace-collapsed preview clipped to 120 runes with `…`, multimodal text parts flattened; assistant/tool payloads are not returned. The id is exact then redirected to the resume tip. `next_cursor` is the last entry's logical first-row id (`sort_id`) when `has_more`, else null; `total` counts every eligible prompt, including when the page is empty. Hidden kinds, synthetic background/async notices, compression-continuation markers, and pure handoff summaries are omitted; a hidden compaction carrier still surfaces the live ask after the official end marker. POST stays 405. Leftover: GET `/api/sessions/{id}/messages/around`, messages `_project_for_display`, other-profile `?profile=` (must not read a real `~/.hermes`), and indexed `display_order` SQL when already backfilled. Existing list/detail/search/stats/messages/health/status/identity/idle/ws/config routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D127 | P10v mounts official v0.23.6 token-gated GET `/api/sessions/{session_id}/messages/around` (web_routers.sessions.manage_router.get_session_messages_around) as its own literal path on the existing loopback-only `hermes serve`, so it is not taken as `GET /api/sessions/{id}/messages`. 401 typography is `{"detail":"Unauthorized"}` (token is checked before the store gate). Missing or empty `state.db` is the same official 503 typography as the list and does not create the file. Session resolve matches /timeline: exact ids only (never prefix guesses), then the resume tip; unknown or unowned ids are 404 `"Session not found"`. A `row_id` that is not a DISPLAY-history human prompt (missing, assistant/tool, rewind, foreign session, or empty preview) is 404 `"Prompt not found"`. Query typography: `row_id` is required `ge=1` (omitted is 422 `missing`); `limit` defaults to 120 and is `ge=1, le=120` (121 is 422, not capped). The body is official `{session_id, profile, messages, pagination:{row_id,limit,returned,order,offset,total,has_older,has_newer}}` with `order` always `"oldest"`. The page is the DISPLAY set (active or compacted, never rewind) starting at the timeline representative, so it lines up with `/timeline` `row_id`. Messages are `as_wire_row()` plus the around-path subset of `_project_for_display`: a compaction carrier keeps physical content and surfaces the live ask as `display_content` (drops `display_kind` unless it is `content_refused`). The GET does not write `display_order`. POST stays 405. Leftover: the rest of `_project_for_display` (untyped scaffold `hidden`, `inline_images=false`, failed-turn kinds, history commentary) and applying that projection to GET `/messages`; other-profile `?profile=` (must not read a real `~/.hermes`). Existing list/detail/search/stats/messages/timeline/health/status/identity/idle/ws/config routes are unchanged. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D128 | P10w applies official v0.23.6 `_project_for_display` typography to token-gated GET `/api/sessions/{id}/messages` and GET `/api/sessions/{id}/messages/around` on the existing loopback-only `hermes serve`. Shared `store.ProjectForDisplay` covers: untyped `[System:]` scaffold `display_kind: hidden` (typed notices such as `model_switch` kept); `inline_images=false` `_coerce_message_text(..., image_urls=False)` typography (`"what is this?\\n[image]"`, default true leaves decoded parts); exact-notice `failed_turn` kinds (quoting the notice stays untyped); inflight restatement, steer unwrap, and `withheld_prompt` `display_content`; compaction carriers aligned with the P10v around subset (physical content kept, live ask as `display_content`, `display_kind` dropped unless `content_refused`; pure handoff is `hidden`); and history commentary (`display_commentary` / `display_reasoning`) gated by the process `HERMES_HOME` `display.show_commentary` and `display.interim_assistant_messages` (defaults true; unreadable policy disables; a real user `~/.hermes` is never read). Official fields only — no invented keys. Existing list/detail/search/stats/messages/timeline/around/health/status/identity/idle/ws/config typography is unchanged. POST stays 405. Leftover: `tool_call_labels` (BRIDGE_TOOL_NAMES), full official think-strip of tool-call XML / unterminated blocks, `fence_recalled_context`, `redact_sensitive_text` on commentary (tests use no secret-shaped fixtures), and other-profile `?profile=`. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D129 | P10x implements official v0.23.6 `?profile=` home switching on the existing loopback-only `hermes serve` read-only routes that already support the query (token-gated GET `/api/config`, GET `/api/sessions`, GET `/api/sessions/{id}`, GET `/api/sessions/search`, GET `/api/sessions/stats`, GET `/api/sessions/{id}/messages`, GET `/api/sessions/{id}/timeline`, and GET `/api/sessions/{id}/messages/around`). `none`/`""`/`current` (case-insensitive) stay on the process `HERMES_HOME` and keep the existing `profile` / `is_default_profile` stamp. Named ids are resolved only under that process home's official profiles root (the process home itself, or `<root>` when the process is already `<root>/profiles/<name>`): `default` is that root; other live names are `<root>/profiles/<id>` and require an official identity marker (`config.yaml` / `.env` / `SOUL.md` / `profile.yaml` / `auth.json` / `state.db`). Discovery never falls back to the real user `~/.hermes`, never follows a symlink out of the process root, and a request does not create a missing profile or `state.db`. Sessions typography normalizes then validates (400 official invalid/reserved copy, then 404 `Profile '<canon>' does not exist.`); GET `/api/config` validates the name as given (`_resolve_profile_dir`). Official search typography still returns `{results:[]}` for an empty `q` without resolving `profile`. Leftover: `_project_for_display` leftovers (`tool_call_labels`, full think-strip, `fence_recalled_context`, commentary `redact_sensitive_text`), public schema `?profile=` overlay, and `resume`/`fork`/`session/prompt` stay `-32601`. |
| D130 | P10y completes official v0.23.6 `_project_for_display` leftovers on token-gated GET `/api/sessions/{id}/messages` and GET `/api/sessions/{id}/messages/around`. `tool_call_labels` is emitted only for official `BRIDGE_TOOL_NAMES` (`tool_call`, `tool_search`, `tool_describe`) using official `labels_for_call` / `as_payload` typography (connector/MCP/local/unnamed entries inside `tool_call`; non-bridge top-level calls stay unlabeled). History commentary now uses official `strip_think_blocks` (closed reasoning and tool-call XML, named `<function name=…>` blocks, unterminated open tags, orphan tags, stray closers, and unclosed tool-call / arg fragment lines), `fence_recalled_context` (block-shaped `<memory-context>` spans only; inline mentions kept), and enable-gated `redact_sensitive_text` (`redact_secrets` default true; unreadable policy still redacts; `force=False`). Tests use only `TESTONLY-…` fixtures and do not print commentary bodies. Skin `tool_emojis` overrides and public GET `/api/config/schema?profile=` overlay stay leftover. Existing P10w typography, list/detail/search/stats/timeline/around/config/health routes, and `resume`/`fork`/`session/prompt` `-32601` are unchanged. |
| D131 | P10z ports official v0.23.6 `?profile=` overlay on public loopback GET `/api/config/schema`. Official current aliases (`None` / `""` / `current`, case-insensitive) stay on the process `HERMES_HOME` and, when request-time options match the v0.23.6 export snapshot, the handler writes the embedded frozen `official_config_schema.json` bytes unchanged so P10o typography stays byte-identical. Named ids reuse P10x `resolveConfigProfile` (validate as-given, process-root only, never a real `~/.hermes`, no symlink escape, unknown names do not create directories) and official unauthenticated 400/404 typography even without a token. Official `_is_current_profile` does not treat the string `none` as a current alias; that name 404s unless it is a live profile. Overlay follows official `_schema_with_dynamic_provider_options`: `load_config` errors fail-soft to the frozen schema; `CONFIG_SCHEMA` is never mutated; merge only when `_schema_select_options` is a list and the new options differ (`tts.provider` command-type providers from canonical `tts.providers.<name>` and legacy top-level `tts.<name>`, excluding runtime builtins, plus the current `tts.provider`; `memory.provider` is the frozen base plus user `$profileHome/plugins/<name>/` dirs whose `__init__.py` first 8KB mentions `MemoryProvider` or `register_memory_provider`, plus the configured provider if `_normalize_memory_provider_name` is non-empty). Official v0.23.6 `CONFIG_SCHEMA` has no `stt.provider` select-options, so that key is skipped (not invented). Leftover: opportunistic TTS/STT plugin registries, pip entry points, cwd project plugin scans, full AST memory-provider fallback, live `discover_plugins` / `terminal_env_registry` for `terminal.backend`, and skin `tool_emojis`. Public defaults, token-gated GET `/api/config`, sessions typography, and `resume`/`fork`/`session/prompt` `-32601` are unchanged. |
| D132 | P11a (first cut of PLAN P11 插件兼容与长尾, after P10a–P10z) attaches official v0.23.6 SkinConfig `tool_emojis` typography to the built-in default skin on `gateway.ready` for stdio `tui_gateway` and loopback `/api/ws`. Official Python `skin_payload()` omits this key (and still omits `spinner`/`description`); the official built-in default skin also does not define `tool_emojis`, so `_build_skin_config` / `section("tool_emojis")` yields `{}` — a string-to-string object with no invented tool keys. Go keeps the exported official `skin_payload()` snapshot for colors/branding/prefix typography and adds that official default `tool_emojis: {}`. A broken payload still fails soft to empty nested maps without a partial invented palette or invented emoji keys. Theme switching, user `skins/*.yaml` overrides, applying non-empty `tool_emojis` to `tool_call_labels`, and schema overlay registry / `terminal.backend` discovery stay leftover. `resume`/`fork`/`session/prompt` stay `-32601`. |
| D133 | P11b applies official v0.23.6 SkinConfig `tool_emojis` overrides to `_project_for_display` `tool_call_labels` the same way as `agent.display.tool_labels_for_call`: when `label.name` is a key in the override map, only the `emoji` field of official `as_payload` typography changes (kind/app/action/text/name/preview and key order stay). Nil/empty maps keep the built-in BRIDGE emoji typography (🔎/📖/🔗/🔌) and P11a empty-default ready skin. Theme switching and user `skins/*.yaml` loading stay leftover this slice; overrides are passed via `DisplayProjectOpts.ToolEmojis` (fixture maps in tests; serve GET `/messages` and `/around` still pass nil so they keep empty-skin typography until a later skin-load cut). Non-bridge tool names in the override map do not invent labels. Schema overlay registry / `terminal.backend` discovery, `resume`/`fork`/`session/prompt`, OAuth, portal, public bind, SPA, and config/session writes stay leftover. |
| D134 | P11c wires official v0.23.6 skin `tool_emojis` into token-gated GET `/api/sessions/{id}/messages` and GET `/messages/around` via existing `DisplayProjectOpts` / `_project_for_display`. When `ToolEmojis` is nil, `toolEmojisForHome(Home)` resolves official `load_skin(display.skin)` typography for that profile home only: read `display.skin` from `$home/config.yaml` (default `default`), then open the single file `$home/skins/<name>.yaml` if it is a regular file under home (no symlink escape, no skins directory listing). Built-in default has no `tool_emojis` → `{}` keeps P10y/P11b empty-mapping label emoji typography. A fixture user skin for the configured name can supply non-empty overrides that appear on the HTTP `as_payload` emoji fields. Theme-switch RPCs, listing every `skins/*.yaml`, and inventing non-official fields stay leftover. Schema overlay registry / `terminal.backend`, `resume`/`fork`/`session/prompt`, OAuth, portal, public bind, SPA, and config/session writes stay leftover. |
| D135 | P11d extends public GET `/api/config/schema` `?profile=` overlay discovery with official memory-provider leftovers that stay filesystem-only: (1) AST fallback when the first 8KB of `__init__.py` misses the cheap `MemoryProvider`/`register_memory_provider` heuristic (docstrings/comments stripped so they do not count); (2) cwd `./.hermes/plugins` when `HERMES_ENABLE_PROJECT_PLUGINS` is official-truthy (`1`/`true`/`yes`/`on`, case-insensitive). Live `discover_plugins()` / `terminal_env_registry` for `terminal.backend`, opportunistic TTS/STT plugin registries, and pip entry-point enumeration stay leftover — the first two execute plugin/import code and are refused for safety (frozen `terminal.backend` options remain). No invented `stt.provider` field. P10o frozen bytes and P10z tts/memory fixture overlays stay. |
| D136 | P11e adds official v0.23.6 `hermes_agent.memory_providers` pip entry-point **name** enumeration to public GET `/api/config/schema?profile=` overlay by read-only scanning `entry_points.txt` under `PYTHONPATH` directories and `$VIRTUAL_ENV/lib/python*/site-packages` (`*.dist-info` / `*.egg-info`). Values after `=` are never imported; symlink roots/dist dirs that escape the scan root are refused. Official TTS/STT schema overlay has no pip entry-point group — it uses in-process registries after `discover_plugins()` — so forged TTS EP groups are ignored and TTS/STT registry discovery stays leftover. Live `discover_plugins`/`terminal.backend` stay skipped for safety. P10o frozen bytes, P10z overlays, and P11d AST/project tests stay. |
| D137 | P11f implements a read-only official-aligned `hermes plugins list` (`ls` alias) over fixture `$HERMES_HOME/plugins` only: scan `plugin.yaml`/`plugin.yml`/`plugin.json` metadata (no plugin import/exec, no mkdir); `--json`/`--plain`/`--enabled`/`--user`/`--no-bundled`; empty discovery typography matches official early-return (including under `--json`); status from `plugins.enabled`/`plugins.disabled` + `memory.provider` active names + user-layer model-provider default-on; symlink escape refused; foreign-harness/staging dirs skipped. Bundled tree scan, pip `hermes_agent.plugins` entry points, catalog/provenance/removed annotations, Rich table bytes, left-core legacy identity keys, install/enable/disable/show/toggle, and live `discover_plugins` stay leftover (other `hermes plugins *` remain exit 70). |
| D138 | P11g implements read-only official-aligned `hermes plugins show` (`info` alias) for fixture user plugins discovered by P11f: resolve by manifest name, registry key, or unique key leaf (ambiguous leaf → not found); print non-TTY name/version/description/status/source/key/emits/listens; missing plugin → exit 1 with official not-found typography. No plugin import/exec. Runs-in (AST isolation audit), Sign-in (`requires_auth`/OAuth notices), Settings (`collect_fields`), left-core legacy aliases, catalog install-dir lookup, bundled/entrypoint show, and mutating verbs stay leftover. |
| D139 | P11h adds official `Runs in:` on `hermes plugins show` for non-bundled user plugins via a read-only isolation audit (never import/exec): no `__init__.py` → portable; clean Python package → host; `kind: platform`, unsupported `ctx.*` calls, direct registry calls, and dashboard streaming markers → in_process. Label respects `plugins.isolation` / `HERMES_PLUGIN_HOST_PROCESS` (default Hermes process; host mode → plugin host or refused). Comment/docstring mentions are stripped before scanning. Full Hermes-module alias/patch AST visitor, Sign-in, and Settings lines stay leftover. |
| D140 | P11i extends `hermes plugins show` with official Sign-in (from manifest `requires_auth` only — no OAuth client parse, no `hermes auth add`, no login) and Settings count (`config_schema` valid keys + `requires_env` not already covered by secret `env:`; reserved roots skipped). Counts never read `.env` or config values; show never prints secret values. OAuth Sign-in clauses and settings value display stay leftover. |
| D141 | P11j implements read-only official-aligned `hermes kanban boards list` (bare `kanban boards` defaults to list): filesystem discovery under `HERMES_KANBAN_HOME` else `get_default_hermes_root` (`$HERMES_HOME`); synthetic `default` board always present; named boards require `board.json`; `--json`/`--all`; current from `HERMES_KANBAN_BOARD` / `kanban/current`; optional read-only SQLite task counts (never create DB); symlink escape refused. create/switch/rm/init/task verbs stay exit 70. No writes to board pointer or metadata. |
| D142 | P11k implements read-only official-aligned `hermes kanban boards show` (`current` alias): resolves the active board via P11j rules (`HERMES_KANBAN_BOARD` / `kanban/current` / `default`); prints display name, optional description, DB path, and read-only task totals/counts; never creates DB/pointer/`board.json`. create/switch/rm/init/task verbs stay exit 70. |
| D143 | P11l implements read-only official-aligned `hermes kanban list` (`ls`): SELECT from the current board DB only (`mode=ro`); missing DB/table → `(no matching tasks)` without creating `kanban.db`/`current`/`board.json`. Skips official `init_db` and `recompute_ready` (writes) so list reflects on-disk rows. Supports `--json`/`--status`/`--assignee`/`--mine`/`--archived`/`--sort`/tenant/session/workflow filters; multi-board header via P11j discovery. create/assign/complete and other mutators stay exit 70. |
| D144 | P11m implements read-only official-aligned `hermes kanban show <task_id>` (distinct from `kanban boards show`): open current-board SQLite `mode=ro` only; missing DB/task → stderr `no such task: …` exit 1; never create `kanban.db`/`kanban/current`/`board.json`; never `init_db`/`recompute_ready`. Core field typography + optional related SELECTs (`task_links`/`task_comments`/`task_events`/`task_runs`/`latest_summary`); `--json`; paired `--state-type`/`--state-name` (exit 2 if one alone). Leftover: diagnostics/graph, config `kanban.failure_limit` line (always DEFAULT_FAILURE_LIMIT=2 unless task.max_retries set), Python dict-repr event payloads (emit compact JSON). create/assign/complete/block/dispatch stay exit 70. |
| D145 | P11m leftovers for show stay; P11n implements read-only official-aligned `hermes kanban diagnostics`/`diag`: open current-board SQLite `mode=ro` only; never create `kanban.db`/`kanban/current`/`board.json`; never `init_db`/`recompute_ready`. Ports the official rule engine minus `triage_aux_unavailable` (needs full runtime model/aux config) and `stale_running` (host-prefix + live PID probe) — those stay leftover. `--json` trailing allowlist row; `kanban.dispatch_profiles` summary from fixture user config only (key absent → `any`; no real `~/.hermes` profile dir probe). `--task` not-found → exit 1; `--severity` floor filter. Graph context via read-only `task_links` JOIN. create/assign/complete/block/dispatch stay exit 70. |
| D146 | P11o completes P11n leftover diagnostics rules `triage_aux_unavailable` and `stale_running` read-only. CLI/`ListDiagnostics` merges official-shaped `config_from_runtime_config(load_config())` from fixture `$HERMES_HOME` (never invents fields; empty cfg still silent for triage). `stale_running` uses hostname claim-lock prefix + POSIX `/proc` PID liveness (zombie=dead); does not signal/kill processes. Boot-witness `\|` fingerprint equality vs live process start-time compare stays leftover — unverifiable fingerprints do not suppress the diagnostic (fail-closed). create/assign/complete/block/dispatch stay exit 70. |
| D147 | P11p completes the P11h leftover Hermes-module alias/patch AST visitor for `hermes plugins show` Runs-in: read-only gpython AST walk mirrors official `_SourceVisitor` (Import/ImportFrom aliases, Assign/AugAssign attribute patches, setattr, aliased registry calls, model-provider `create_client`, unsupported ctx with line numbers). Never imports/executes plugin code; fixtures only. Files gpython cannot parse (f-strings/async/match) fall back to the P11h comment/string-stripped substring scan. HOST_SKIPPED/DEGRADED notes are not printed on the Runs-in summary line (official summary uses reasons only). Sign-in/Settings already shipped; install/enable/disable and live discover stay leftover. |
| D148 | P11q extends read-only `hermes plugins list`/`show` discovery to official `_discover_all_plugins` order: bundled tree via `HERMES_BUNDLED_PLUGINS` only (hermes-agent-go has no in-repo default plugins/; unset → empty bundled layer; fixtures set the env; never `~/.hermes`), then user/git under `$HERMES_HOME/plugins`, then pip `hermes_agent.plugins` entry points from local dist-info/egg-info (name/version/summary + opaque `module:attr` path slot; never import/exec RHS). Directory keys win over entry points (`setdefault`). Bundled list skips memory/context_engine/computer_use/model-providers/config_backends. Bundled `backend`/`platform`/`model-provider` are default-on. Show skips Runs-in/Settings when Dir is not a real directory (entrypoint). Catalog/provenance, left-core aliases, live `discover_plugins`, install/enable stay leftover. |
| D149 | P11r adds read-only list Source annotations from fixture `$HERMES_HOME/plugins/.install-metadata.json`: `catalog:<tier>@<sha8>` (nested `catalog` block, or in-memory legacy `catalog_name`/`catalog_tier`/`revision` without migrating/writing) else `git pinned@<sha8>` when `pinned`+`revision`, else discovery source. Symlink sidecars refused; in-tree `.hermes-catalog.json` ignored (forgable). Live-catalog adopt/handoff, removed kill-list (`resolved_removed_entries`), Rich provenance-class sub-rows, and any metadata writes stay leftover. `hermes plugins show` keeps discovery Source (not the list label). |
| D150 | P11s completes P11m leftover `kanban show` max-retries typography: when `task.max_retries` is NULL, read fixture `$HERMES_HOME` `kanban.failure_limit` (official `_kanban_config`); if set and ≠ `DEFAULT_FAILURE_LIMIT` (2) print `(config kanban.failure_limit)`, else `(default)`. Task value still wins with `(task)`. Also folds the P11r follow-up compile fix: `plugins.Format(..., meta)` call sites in `p11f_list_test.go` / `p11q_discover_extra_test.go` pass `nil` InstallMetadata. No kanban writes; graph CLI / diagnostics-on-show / mutators stay leftover. |
| D151 | P11t adds official `hermes kanban show` Diagnostics section (text path only): when `!JSON`, load read-only `task_graph_context` + `compute_task_diagnostics` (fixture RuntimeDiagConfig) and print after `created` with `with_kind=False` typography. JSON show omits diagnostics (official). No dedicated `kanban graph` CLI in v0.23.6 listing — graph context is the show/diagnostics feed. Never creates DB/pointer/`board.json`. Mutators stay exit 70. |
| D152 | P11u adds fixture-only `hermes plugins list` removed kill-list annotations: `HERMES_PLUGIN_CATALOG/removed.yaml` UNION `$HERMES_HOME/cache/plugin-catalog.json` `removed` (no live fetch, no writes, no plugin import/exec). Match official name/catalog_name/repo via `_normalize_repo`; JSON `removed` reason field; default (non-plain) path prints stripped `✗ … was removed…` footers before tip footers; `--plain` omits footers (official). Symlink sidecars refused. Source column (catalog/pin/discovery) unchanged. Rich provenance-class sub-rows, live `resolved_removed_entries`, install/enable/`--allow-removed`, and metadata writes stay leftover. |
| D153 | P11v adds read-only official provenance-class sub-rows on default `hermes plugins list` (non-json/plain): 2x2 over install-metadata row + `.git` marker (`git`/`manual`/`self-cloned`/`drift`). Sub-row only when Source column is bare `user`/`git` (not catalog:/git pinned@) and class ≠ `git`, matching official Rich gate. Non-TTY typography places stripped `provenance: {klass}` in the compact name column (Rich Description-column stand-in; no Rich table bytes). JSON/`--plain` omit sub-rows. Symlink `.git` escaping the plugin dir treated as absent. Never runs git, never writes sidecar, never reads `~/.hermes`. Live adopt/origin-URL display beyond class, install/enable, and Rich table layout stay leftover. |
| D154 | P11w completes `FindUser`/`Identity` left-core leftovers: static v0.23.6 `LEFT_CORE` `plugin_key`/`plugin_names` → catalog `plugin` table (no migration predicates, no real-home probes). `LegacyPluginAlias` remaps show/find input; `LegacyPluginKeys` expands status identity so `plugins.enabled: [observability/langfuse]` enables catalog `langfuse`. Catalog install-dir lookup via read-only `.install-metadata.json` `catalog.name` (unique hit only; ambiguous → miss). No writes, no live catalog, no adopt/origin-URL mutators. Also locks install/enable/disable/update/adopt at exit 70 with automation (no real install). |
| D155 | P11x adds fixture-only `hermes plugins search`/`browse` over `HERMES_PLUGIN_CATALOG` `*.yaml` (excludes `removed.yaml`; never `load_catalog_live`). Official filter (name/description/tools), JSON envelope `{query,results}` with `needs_newer_hermes:false` (requires_hermes compare leftover), empty typography, non-TTY compact rows + Details/Install footer. Symlink escape refused; unset catalog → empty. Image/docs host validation skipped (fields cleared/ignored). Live catalog, `plugins info` catalog detail, validate/install stay leftover. |
| D156 | P11y adds fixture catalog `hermes plugins info` details (official `cmd_info` typography, Rich stripped) over `HERMES_PLUGIN_CATALOG`. Official argparse aliases `info`→`show`, so the Go handler inspects argv for the `info` spelling and runs catalog-first there; bare `plugins show` stays installed-only (P11g). Also ports `requires_hermes` via `versionSatisfies` against `version.Version` (0.23.6) and fixture removed kill-list on info. No live catalog; no writes. |
| D157 | P11z adds read-only slash `/backup snapshot list` (and bare `/backup snapshot` → list) over fixture `$HERMES_HOME/state-snapshots/*/manifest.json` (official `list_quick_snapshots` + `_snapshot_list` EN typography). Symlink roots/entries refused; list never creates the root. `create`/`restore`/`prune` and `/backup export|import` stay explicit not-implemented; `hermes backup` / `hermes import <zip>` / `plugins validate` stay exit 70. No zip create/restore writes; no TTS/STT; no live discover. |
| D158 | P12a (P11 letters exhausted → P12 long-tail) ports a **static-only** `hermes plugins validate <path>`: directory/manifest/fields/requires_hermes/config_schema/requires_env/loadable + existing AuditPluginDir isolation; Rich-stripped ✓/✗/⚠/◆ typography and `--json` envelope. Never imports plugin code, never installs deps, never writes; symlink plugin roots refused. `--install-deps` stays exit 70. Capability probe, security scan, deep oauth, python-deps, private-import/core-override/desktop/language-pack leftover. Declared oauth fails closed until deep admission is ported. TTS/STT `/voice` and backup create/restore not in this chunk. |
| D159 | P12b extends static `plugins validate` with (1) official private-import AST warnings via embedded v0.23.6 `plugin_api.json` + generated `MOVES` map + gpython Import/ImportFrom walk (TYPE_CHECKING skipped; warn-only, never fail); (2) structure-only security scan (`symlink_escape`/`bytecode_file`/`binary_file`/size/count limits → safe/caution/dangerous) without skills_guard content patterns or git ls-files. Summaries use pattern ids only (no secret/path echo). Private-attribute harvest, content threat patterns, capability probe, `--install-deps` leftover. |
| D160 | P12c adds RE2-safe critical/high `skills_guard.THREAT_PATTERNS` content scan to `plugins validate` (72 patterns; 28 lookahead-only patterns omitted). Applies official CODE_EXEMPT on code extensions and SEVERITY_REMAP (`hermes_env_access`→medium, `curl_pipe_shell`→high). Findings/summaries report **pattern ids only** — never match text, paths, or secret-shaped snippets. Structure scan summaries also pattern-id-only. Capability probe / `--install-deps` / lookahead patterns leftover. |
| D161 | P12d ports read-only slash `/voice status` typography (EN): Mode/TTS/Recording/Record key + Requirements. Audio never probes mic/PortAudio — always `MISSING (audio-io extra unavailable)`. STT reads fixture `stt.enabled`/`stt.provider` only (explicit native label → OK; disabled → DISABLED; else MISSING); no credential, install, or live plugin discovery. `/voice` on/off/tts/bare stay not-implemented. No CONFIG_SCHEMA inventions (no stt.provider select-options). Lookahead threat patterns not expanded this chunk. |
| D162 | P12e skips inventing TTS Requirements lines (`/voice status` officially shows TTS as ON/OFF only; `check_tts_requirements` can install). Instead ports official `check_language_packs` into static `plugins validate`: `provides_locales` parse, `locales/<id>[.<surface>].yaml` scan (symlink-safe), text-only leaves, missing-core fail, undeclared warn; English key reference skipped when catalog absent (same as official). No import/exec/capability probe/`--install-deps`. core-override / desktop / lookahead patterns leftover. `/voice` on/off/tts stay stubs. |
| D163 | P12f ports official `check_desktop_surface` as a **RE2-safe** static subset: comment-strip state machine (no lookbehind), forbidden rules with `eval`/`new Function`/dynamic-import (SDK allowlist post-filter)/remote-import/script/app-DOM/preview-guest, plus review-cue warnings. Silent with no desktop surface; symlink root `plugin.js` / `desktop/` ignored. Regex-literal masking for markup sanitizers leftover (may false-positive). core-override AST not ported this chunk (needs Hermes top-level harvest). No capability probe / `--install-deps` / TTS invent. |
| D164 | P12g ports official `check_core_override` as a **static AST subset**: embedded v0.23.6 Hermes top-level name set (no live checkout / `~/.hermes` walk); runtime import-closure of `__init__.py` + `dashboard/`; import-taint; direct rebind sinks (attr assign/delete, `sys.modules[core]`, `setattr`/`delattr`, `patch`/`patch.object`). Private-state mutators (`._hooks.append` etc.) and param-patcher helpers leftover. Lookahead threat patterns not expanded (RE2 cannot host official lookahead without inventing looser rules). No capability probe / `--install-deps`. |
| D165 | P12h extends core-override with official **private-state mutators**: assignment taint with `calls=True` (core-returning calls), mutator methods on private core chains (`append`/`clear`/`setdefault`/…), nested-mutator de-dupe, public chains stay clean. Param-patcher helpers and python-deps declaration checks leftover. No capability probe / `--install-deps`. |
| D166 | P12i ports official `_check_python_dependencies` as **declare-only**: read `plugin.yaml` `python_dependencies`/`pip_dependencies` or non-generated `pyproject.toml` `[project].dependencies`; `python_runtime: external` short-circuit; direct-URL warn; `hermes-agent` filtered from installable count; invalid list/PEP 508 → `declaration invalid`. Never pip install, never network resolve, never `--install-deps`. Symlink `pyproject.toml` ignored. Minimal PEP 508 lite (not full packaging). Param-patchers leftover. |
| D167 | P12j completes core-override **param-patcher / param-mutator helpers**: summarise function/method bodies for parameter rebinds and private-state mutators; call-sites with core args report `name(arg, ...)` / `name(<core>, ...)`. Container method receivers exempt. Nested defs + class methods (self offset) covered. Full namespace-escape / container-vet parity leftover. No capability probe / `--install-deps`. |
| D168 | P12k ports official `private_attribute_findings` warn half of `check_private_imports`: embedded v0.23.6 core private-method harvest (`data/core_private_methods.txt`, no live checkout / `~/.hermes`); AST Attribute access warn (`rel:line expr` ≤80); `self`/`cls` and plugin-owned names excluded. Never fails admission. Lookahead threat patterns / desktop regex-literal-mask / capability probe / `--install-deps` leftover. |
| D169 | P12l ports official desktop `_mask_regex_literals` for the **script injection** markup rule only: length-preserving blanking of JS regex literals (lookbehind via state machine) and matcher-style `new RegExp("...")` (`.replace`/`.test`/`.exec` …); string payloads and builder `.source` still refuse. Other forbidden rules keep unmasked haystack. No JS exec. Lookahead threat patterns leftover. |
| D170 | P12m enables the **24 official lookahead/lookbehind** critical/high `THREAT_PATTERNS` omitted by P12c: same upstream pattern text embedded (`threat_lookahead_patterns.json`), compiled with `regexp2` + IgnoreCase (not loosened RE2 approximations). Hit/miss fixtures prove id-level parity with Python `re` (IGNORECASE). Scan summaries still pattern-id only; CODE_EXEMPT unchanged. No capability probe / `--install-deps`. |
| D171 | P12n adds official skills_guard **medium/low** `THREAT_PATTERNS` (38 rows / 37 ids): same upstream pattern text; RE2 when possible, else regexp2 for lookaround. Content scan records them (pattern-id only); `plugins validate` security summary still flags **critical/high only** (official). CODE_EXEMPT unchanged. No capability probe / `--install-deps`. |
| D172 | P12o ports official core-override **namespace-escape / container-vet**: `_NAMESPACE_ESCAPES`, per-module rebound ctors + container receiver names, helperIndices exemption matches official (display/ctor or Name in containers — removed the looser mutator-without-private-segment shortcut). Star-import / `globals()` / attr-writes / rebound `set` / nonlocal+comprehension shadow cases align. gpython 0.2 cannot parse walrus `:=`, so NamedExpr container-rebind fixtures stay leftover. Helper finding strings use `callName` (official `_call_name`) for `rec.bind(...)` typography. No capability probe / `--install-deps`. |
| D173 | P12p ports official **built-in tool collisions** declared-only (no capability probe / no register recordings): embedded v0.23.6 `BUILTIN_TOOL_NAMES` (62) + `core_ships_platform` set + `hermes-discord` extras; typography matches official pass/fail details. Probe-recorded registrations leftover (cannot subtract live register() shadows). Portable `plugin.json` validate also runs security scan + desktop (official); MCP server trust/costs/availability still leftover. Removed stale lookahead leftover warn. No `--install-deps`. |
| D174 | P12q ports portable Agent Plugins **MCP trust / costs / availability** (read-only): orphan `servers` vs `mcp.json` fail typography; `trust: untrusted` and costed-tool spend-limit details match official; availability subset reports `no_requirements` / `missing_app` / `unsupported_os` without spawning or mkdir under PLUGIN_DATA. Soft `plugin.json` without MCP surface stays name+security+desktop (no forced `$schema`). Full stdio path translate / skills / SSE / version-inspect leftover. No capability probe / `--install-deps`. |
| D175 | P12r extends portable validate with **skills diagnostics** + **stdio shape / SSE reject** (read-only): `skill:<dir>:` warnings match official name-mismatch typography; invalid stdio command emits `mcp:<name>: …` and is omitted from admitted servers (orphan if declared); SSE stays `portable sse transport is not supported`. No PLUGIN_DATA mkdir, no MCP spawn, no symlink follow out of plugin root. Full `./` path expand / remote URL translate / version-inspect leftover. No capability probe / `--install-deps`. |
| D176 | P12s ports portable stdio **`./` / `${PLUGIN_ROOT}` / `${PLUGIN_DATA}` path expand** for validate admission (official `_resolve_scoped_path`, `create_data=False`): escape → `mcp:<name>: path escapes its resolved root` without echoing paths; symlink targets that EvalSymlinks outside the base fail closed; logical PLUGIN_DATA root is never mkdir'd. Remote URL translate / version-inspect leftover. No capability probe / `--install-deps`. |
| D177 | P12t ports portable **version-inspect / availability detail**: `requires.min_version` without a version source fails with official declaration typography; availability details use official `state[, version V][, path P]` (plist XML `CFBundleShortVersionString` / `CFBundleVersion` on darwin bundles; unreadable plist → `version_too_old`). No spawn, no remote, no PLUGIN_DATA mkdir. binary plist / pe_resource / uninstall_registry fixture completed in P12u. No capability probe / `--install-deps`. |
| D178 | P12u extends portable version-inspect: **binary Info.plist** (bplist00 flat string dict) aligned with official `plistlib` `_plist_version`; **pe_resource** reads VS_FIXEDFILEINFO `FileVersion` from PE bytes (fixture-safe, no WinAPI) for win32 resolve simulation; **uninstall_registry** uses a test-only lookup hook (never real winreg / no production registry); declaration requires `display_name_prefix` and rejects pe/uninstall under non-win32. No spawn, no remote, no PLUGIN_DATA mkdir, no real `~/.hermes`. Remote URL translate leftover. No capability probe / `--install-deps`. |
| D179 | P12v ports portable declaration **location / liveness typography** (read-only): `location_is_rooted`, list/mapping location kinds (`command`/`snap`/`flatpak`/`app_bundle`/`uninstall_registry`) shape gates, `server_json` path rootedness, `endpoint_path` plain-path regex + `..` reject, liveness key-name identifiers, unknown OS keys. Availability tries string-path lists in order (first present). No server_json read, no dial, no PATH/flatpak/snap/app-dir resolve I/O, no WinAPI/registry. Remote URL translate leftover. No capability probe / `--install-deps`. |
| D180 | P12w ports portable **streamable-http remote URL/header validate** (official `_validate_remote_url` / `_validate_headers` / `_translate_remote` admission): absolute http(s), no userinfo/fragment, HTTP only for localhost/loopback IP, header name RFC token + case-insensitive uniqueness + no CRLF values, unknown remote fields rejected. Diagnostics `mcp:<name>: …` match official ValueError text; invalid remotes are omitted from admitted servers (stdio siblings preserved). No dial, no redirect follow, no header echo of secrets. Location-kind resolve I/O leftover. No capability probe / `--install-deps`. |
| D181 | P12x ports portable **`requires.gpu` declaration typography** + availability gate without hardware probe: only `nvidia` (official `GPU_LABELS`); unknown requires keys / non-bool `requires.app` fail; availability treats host GPU class as **`unknown` by default** (official pass path — no sysfs/WMI/registry read); test hook may simulate `intel`/`nvidia` for `unsupported_gpu` / pass typography; OS gate still runs before any GPU class read. No capability probe / `--install-deps`. |
| D182 | P12y ports portable **server `timeout` declaration gate** + **SSE reject-shape typography**: `timeout` must be a positive number ≤ CPython `threading.TIMEOUT_MAX` (9223372036; bool/str/0/neg/inf/nan rejected) with official `timeout must be positive seconds within the platform wait limit` text; SSE malformed remote entries report `invalid remote entry` before `portable sse transport is not supported`. No dial, no wait primitive, no MCP spawn. Location-kind resolve I/O leftover. No capability probe / `--install-deps`. |
| D183 | P12z ports portable **plugin.json manifest field/name gates** (official `_validate_manifest` subset) + server unknown-key warn typography: Agent Plugins v1 `$schema` enforces name regex (no `--`/`..`), string metadata fields, keywords/author shape, extension namespace objects; unknown top-level fields and non-object `extensions` are nonfatal `manifest: …` warnings; soft plugin.json without `$schema` stays schema-optional (D174). Server `ignored unknown keys ['…']` matches Python `sorted(...)` quote typography. No import/exec. Location-kind resolve I/O leftover. Informal long-tail continues as **P13a** (not a new formal phase). No capability probe / `--install-deps`. |
| D184 | P13a (informal long-tail after P12z, not a new formal phase) wires fixture catalog **`needs_newer_hermes`** on `hermes plugins search`/`browse` to official `catalog_hermes_error`: JSON value is the held reason string or `null` (not a bool); non-TTY name column gets stripped `needs Hermes <spec>` subtitle. Same `versionSatisfies` / `version.Version` gate as `plugins info`. Fixture `HERMES_PLUGIN_CATALOG` only; no live fetch, no install. Soft plugin.json schema-optional unchanged. No capability probe / `--install-deps`. |
| D185 | P13b (informal long-tail) ports catalog **`default: ">=X"` resolution** (official `_default_here`): `true`, or comma-AND comparator clauses matching `_DEFAULT_SPEC_CLAUSE_RE`, judged with the same `versionSatisfies`/`version.Version` gate as `requires_hermes`; invalid specs are not defaults; only official/verified tiers may keep `default`. Fixture `HERMES_PLUGIN_CATALOG` only; no install, no live fetch. Image/docs URL gates completed in P13c. No capability probe / `--install-deps`. |
| D186 | P13c (informal long-tail) ports fixture catalog **image/docs/screenshot URL gates** (official `is_allowed_image_url` / `is_https_url`): `image`/`screenshots` require https on `github.com` / `raw.githubusercontent.com` / `*.githubusercontent.com`; `docs_url` requires https with a host. Rejected URLs are cleared (entry still loads); no HEAD/GET, no live catalog fetch. No capability probe / `--install-deps`. |
| D187 | P13d (informal long-tail) ports fixture catalog **`entry_capability_summary`** typography (official install/enable prompt paragraph): name/tier/maintainer, description, tool/hook/middleware/env clauses, Platforms / Requires Hermes / Known issues suffixes. Read-only; no install, no network, no live catalog fetch. No capability probe / `--install-deps`. |
| D188 | P13e (informal long-tail) ports fixture catalog **platform-unavailable sentence** as a read-only helper (`CatalogPlatformError` / `NormalizedPlatforms`): official `Plugin '<name>' is unavailable on <os_family>; supported platforms: <list>.` with `windows`→`win32` / `macos`→`darwin` aliases; empty platforms = all OSes. Uses GOOS→os_family mapping (test hook for fixtures); does **not** implement install refuse/write path. No live fetch, no network. No capability probe / `--install-deps`. |
| D189 | P13f (informal long-tail) ports fixture catalog **pin/title helpers** (official `at_catalog_pin`, dashboard `sha_short`, `update_available`, `catalog_titles`): pin match is lowercased sidecar `sha` or `pin` vs entry sha; sha_short is 7 hex chars; update_available when installed sha present and not at pin; titles map omits empty titles. Read-only — no git, no sidecar writes, no live fetch, no install refuse. No capability probe / `--install-deps`. |
| D190 | P13g (informal long-tail) ports fixture catalog **pins/versions/rows_maps** plus read-only **login/browser-page backend provenance** typography (official `catalog_pins` / `catalog_versions` / `catalog_rows_maps` / `login_backend_provenance_error`): maps from one fixture LoadCatalog; provenance is a pure helper over source + catalog block + allow_removed (no ~/.hermes read, no git, no install). No capability probe / `--install-deps`. |
| D191 | P13h (informal long-tail) ports fixture **`catalog_row_fields`** typography (official TUI/desktop installed-plugin row provenance): `CatalogInstallRecordFromBlock` builds the `read_catalog_sidecar` shape; `CatalogRowFields` fills catalog_name/tier/installed_sha and, when pins hit, catalog_sha / catalog_version (null when absent) / update_available via AtCatalogPin. No disk migrate/write, no git, no live fetch. No capability probe / `--install-deps`. |
| D192 | P13i (informal long-tail) ports read-only **plugin capability declaration helpers** (official `CAPABILITY_REGISTRY` / `parse_declared_capabilities` / `capability_set_hash`): 10 v0.23.6 capability ids with consent descriptions; parse drops unknown/non-string entries (fail closed, order-preserving); hash is sha256 over sorted unique ids. `hermes plugins capabilities` stays automated exit 70 (consent/grant UI leftover; no config write). No capability probe / `--install-deps`. |
| D193 | P13j (informal long-tail) ports read-only **capability grant/pending helpers** (`granted_capabilities` / `plugin_capability_granted` / `pending_capabilities` / `declared_set_changed` / `consent_hash`) over fixture entry maps only — no `load_config` / no consent write / no CLI grant UI. |
| D194 | P13k (informal long-tail) ports read-only **portable naming helpers** (`_portable_slug` / `_portable_data_namespace` / `portable_mcp_server_name` / `_display_author`) plus exported `TreeKey` / `IsSkippedPluginDir`. Naming only — no mkdir PLUGIN_DATA, no load_config. |
| D195 | P13l (informal long-tail) ports read-only **config_keys / settings-vs-schema / load-order** helpers (`ConfigKeyPath`, `ManifestConfigKeys`, `ValidateConfigSchemaSettings`, `ResolvePluginLoadOrder`, `ParsePluginDep`). Advisory only — no enable/install/import. |
| D196 | P13m (informal long-tail) ports read-only **manifest kind / requires_hermes error** helpers (`DetectKindFromSource`, `ManifestKind`, `NormalizePluginKind`, `RequiresHermesError`, `EnvNameList`, `ManifestKey`). Source-text scan only — no import / no real-home version probe. |
| D197 | P13n (informal long-tail) ports read-only **plugin settings/state key helpers** (`PluginRelativeSegments`, `NestedPluginValue`/`Mapping`, `PluginSettingsEntry`, `ValidatePluginStateKey`, `PluginDataNamespaceName`). Validation/naming only — no save_plugin_setting / no mkdir plugin-data / no load_config. |
| D198 | P13o (informal long-tail) ports read-only **activation/reload hint typography** + `_repo_name_from_url` / desktop folder naming (`GatewayReloadHint`, `DependencyRestartHint`, `ActivationHint`, `RepoNameFromURL`, `DesktopFolderName`). No gateway probe / no activate / no git. |
| D199 | P13p (informal long-tail) ports read-only **live_notice typography** + known manifest field gates (`LiveNotice`, `MCPToolPrefix`, `KnownManifestFields` / `UnknownManifestFieldsWarning`, `ManifestVersionInt`). No MCP connect / no activate / no import. |
| D200 | P13q (informal long-tail) ports read-only **git URL resolve / plugin-name sanitize / clone+unknown message typography** (`ResolveGitURL`, `SanitizePluginName`, `CloneFailureMessage`, `UnknownPluginMessage`, clone timeout clamp/hint). No network / no git / no clone / no mkdir. |
| D201 | P13r (informal long-tail) ports read-only **selection activation set ops**, subdir stay-inside typography, looks-like-plugin-dir, requires_env missing specs (fixture env), catalog-removed refuse + preserved-files notes. No config write / no install / no git. |
| D202 | P13s (informal long-tail) ports read-only **catalog name gate / kill-list install block typography / surface-delta + repin consent messages / preserve+revision path classify**. No install refuse write path / no repin / no git. |
| D203 | P13t (informal long-tail) ports read-only **detect_components / yaml agent-payload / inspect failure shape** + TriStateFlag/AskYes; CLI exit-70 automation for doctor/remove/config/pack/check-updates/auto-update/idle-tasks. No inspect clone / no install. |
| D204 | P13u (informal long-tail) ports read-only **plugins settings display helpers** (`HumanizeKey`, `DisplayValue`, `SettingsFieldRow`, `MissingRequiredLabels`, `ParseJSONSettingValue`, `SettingsFieldType`, `SecretEnvName`). Secrets never echoed — only set/not set. No config write / no editor UI. |
| D205 | P13v (informal long-tail) ports read-only **plugin pack parse/validate** (`ParsePack`, `ValidateConfigSeed`, forbidden/secret key gates, non-https URL refuse). Text fixtures only — no https fetch / no pack install. |
| D206 | P13w (informal long-tail) ports read-only **pack review/resolve helpers** (`SourceToRepoSubdir`, `ResolvePackPlugins` against fixture catalog, `PackReviewLines`, provenance export entry/warnings). No live catalog fetch / no pack install. |
| D207 | P13x (informal long-tail) ports read-only **OAuth declaration notice/surface** + **settings fields builder** from fixture schema/settings/env-presence (`ParseOAuthClients`, `OAuthNotice`, `OAuthSurface`, `BuildSettingsFields`); `trust-update-url` exit 70. No deep OAuth admission / no config write. |
| D208 | P13y (informal long-tail) ports **requires_auth_notice** (providers + oauth_notice join) into show Sign-in + read-only **plugins_updates** helpers (`HTTPSUpdateURL`, `ParseFeedYML`, `SelfClonedNextStep`, `UpdateURLMismatchReason`, `HeldForNewerHermes`, `VersionIsNewer`). No feed fetch / no git ls-remote / no adopt/update. |
| D209 | P13z (informal long-tail) ports **check_local_provenance** + check-updates status/footer/JSON typography over fixture Provenance (manual/drift/self-cloned/pinned/needs_trusting). No ls-remote, no feed fetch, no sidecar write; `check-updates` CLI stays exit 70. |
| D210 | P14a (informal long-tail) ports **check_provenanced** with injected `Fetch`/`LSRemote`/`CatalogProbe` + check-updates table row/table assembly. No default network, no git, no live catalog; CLI `check-updates` stays exit 70. |
| D211 | P14b (informal long-tail) ports **check_pip_plugins** (injected entry points / versions / PyPI), cadence read helpers (`InstallFingerprint`, `CheckIntervalHours`, `CheckDue`, `CachedGitUpdates`), and unattended hold/summary typography (`HeldWithRef`, `HeldWithRefReason`, `UnattendedSummaryLines`, slash usage/state lines). No pull, no sidecar/results write, no live PyPI. |
| D212 | P14c (informal long-tail) ports **catalog_pins_behind** + report lines (fixture rows + pin map), idle-task read-only name/state/`next_due`/list typography, and `/plugins` slash read-only routing stubs. No marker clear, no idle execute/write, no slash update apply. |
| D213 | P14d (informal long-tail) ports idle **`_due` / `interval_due` / min_idle / run-gate** as read-only helpers with injected `now` (WouldSeed instead of writing), detail list line, idle-tasks CLI variant exit-70 automation. No seed, no execute, no claim. |
| D214 | P14e (informal long-tail) ports **IdleTaskFence** start/recording/close semantics as an in-process stub (no threads/writes), abandon/shutdown warning typography, claim-age abandoned fixture helper; automates plugins unknown-subcommand Did-you-mean + remaining mutator refuse (exit 70 or argparse 2). |
| D215 | P14f (informal long-tail) ports **BuildIdleTaskSpec** / registry key / state+lock relpaths / IdleTaskRun + summary/error boundary helpers; plugins update `--yes`/`--force` refuse typography + auto-update CLI cadence line; slash `autoupdate` alias; exit-70/argparse refuse for check/rm/uninstall/autoupdate/configure/settings aliases. No register/exec/write. |
| D216 | P14g (informal long-tail) ports idle **claim owner JSON** parse + injected `OwnerAlive` / abandon / release-unlink decisions (fixture only, no lock I/O); `PluginsSlashDispatch` mutates flag; doctor/pack refuse automation. No claim create/unlink. |
| D217 | P14h (informal long-tail) ports **/plugins slash list** glance typography (`FormatSlashPluginsList` / none-installed / row glyphs / bundled summary) over fixture rows + `SlashPluginsRoute`; capabilities grant/revoke refuse automation. No live discover_plugins / no enable. |
| D218 | P14i (informal long-tail) wires **`SlashPluginsRoute` into slash `Dispatch`** as `/plugins` (`cmdPlugins`) over `Env.PluginRows` fixtures; update/auto-update on|off stay unimplemented leftover; auto-update status read works. No discover_plugins / no manager / no apply. |
| D219 | P14j (informal long-tail) ports **`SlashPluginRowsFromEntries`** + **`Env.BindPluginRows`**: fill `/plugins` glance from already-discovered `Entry` slices + status sets + optional loaded-info map. No live manager; conversion only (callers may use existing DiscoverUser/All in tests). |
| D220 | P14k (informal long-tail) wires **`fillSlashPlugins`** in CLI `buildSlashEnv`: `DiscoverAll` (same disk scan as `plugins list`) + `BindPluginRows` + auto_apply/check_hours from config; `CheckIntervalHours` accepts YAML `int64`. No manager / no apply. |
| D221 | P14l (informal long-tail) ports **`BuildAuxiliaryTaskEntry`** read-only validation (invalid/alnum/builtin/taken/inherit degrade; no register) + exit-70 automation for bare `plugins` / `update` / `auto-update on|off` / `config`. |
| D222 | P14m (informal long-tail) ports session-env name validation / clash typography + `HookSourceOf` shape (no register, no module import/exec, fixture held rows only). |
| D223 | P14n (informal long-tail) ports **`PluginRegistration` Active/Dispose** idempotent stub + abandoned-load guard typography / registrar name filter (no live manager, no method wrapping). |
| D224 | P14o (informal long-tail) ports **`HermesHomeKey`** / ledger **`ForgetRegistrations`** / evict-stale / `LoadErrorText` / `DistName` over fixtures (no live manager, no dispose side effects from forget). |
| D225 | P14p (informal long-tail) ports **`RestoreMapping`** / **`RemoveNameIfUnowned`** + bare-module scope digest / `DirectoryModuleName` / `PolicyModuleName` (fixture claims only; no import/exec). |
| D226 | P14q (informal long-tail) ports **`PublishStagedRegistrations`** / `SelectStagedForPublish` over fixture staged handles + **`MissingInitPyError`** / `RequireInitPy` typography (no import/exec/manager). |
| D227 | P14r (informal long-tail) ports dual-kind **`DropFallbackHooks`** / ownership + targeted unload key/collect / reverse dispose (fixture maps only; no live manager). |
| D228 | P14s (informal long-tail) ports **`ResolvePluginKey`** variants + unload-all **preledger tool-name** / persistent carryover selection (no registry deregister / no container clear). |
| D229 | P14t (informal long-tail) ports hook-timeout skip selection + skill-name / inject_message warning typography (fixture state only; no worker threads / no register / no inject). |
| D230 | P14u (informal long-tail) ports **`HookCallIdentity`** / timeout-use gate + hook-failure dedupe key/warnings + automation-blueprint reject typography (no workers / no register). |
| D231 | P14v (informal long-tail) ports system-prompt section id/format/budget selection + **`StreamHoldingHook`** / HoldsStreamFromRegistrations (fixture only; no register / no manager). |
| D232 | P14w (informal long-tail) ports **`AdmitPromptSectionText`** skip typography + event emit admission / depth+pending drop warnings (no callable exec / no dispatch). |
| D233 | P14x (informal long-tail) ports **`HookCallbackKwargs`** signature narrowing + subscribe/remove fixture helpers / telemetry setdefault / emit qualify (no live callables / no dispatch). |
| D234 | P14y (informal long-tail) ports pre_tool_call fail-closed **block directives** + held-stream transform selection / rewrite pick (fixtures only; no invoke). |
| D235 | P14z (informal long-tail) ports **VALID_HOOKS** / unknown-hook warning + **pre_llm_call** context/block result-shape helpers (no invoke / no spill). |
| D236 | P15a (informal long-tail; letter rollover) ports **pre_gateway_dispatch** skip/rewrite/allow shapes + **pre_verify** continue/block dialects (fixtures only; no invoke / no event mutation). |
| D237 | P15b (informal long-tail) ports **pre_tool_call** approve/modify dialects + directive resolve (block>approve, modify merge) + **transform_api_error_classification** FailoverReason sanitize / message cap / skipped-valid warning (fixtures only; no invoke). |
| D238 | P15c (informal long-tail) ports **shell hooks** config parse / response route / `_evaluate_result` over fixture diags + **ResolveBlockFromDirective** approval-fail typography (fixtures only; no spawn / no live gate). |
| D239 | P15d (informal long-tail) ports shell-hook **payload field shaping** / serialize + **matcher compile/fullmatch** + consent-key helpers (ApprovedPairs / allowlist parse / effective accept) over fixtures (no spawn / no allowlist write / no prompt). |
| D240 | P15e (informal long-tail) ports **outbound webhook** target parse / event filter / matcher share + payload/HMAC header helpers over fixtures (no HTTP send / no live env / secret asserted set-or-not only). |
| D241 | P15f (informal long-tail) ports **safe-mode / skip registration gates** + hooks list typography helpers over fixtures + automates ``hermes hooks`` exit-70 (no register / no spawn / no send / no allowlist write). |
| D242 | P15g (informal long-tail) ports **hooks doctor / test / revoke typography** over fixtures (mtime drift, smoke result lines, unknown-event) without spawn / FS / allowlist write; CLI stays exit 70. |
| D243 | P15h (informal long-tail) expands **synthetic default-payload key coverage** (17 events; curator paths TESTONLY-) + remaining shell-hook **skip/evaluate log shapes** over fixtures (no spawn / no allowlist write / no path echo of secrets). |
| D244 | P15i (informal long-tail) ports **consent-prompt typography** + consent gate / allowlist entry shape / revoke filter / script-path helper over fixtures (no TTY input / no allowlist write / no spawn); aligns revoke note with official wording. |
| D245 | P15j (informal long-tail) ports **accept_for_launch / launch-consent keys** + **sync_from_config selection** (wanted / new-wire / stale / suspend-removal) over fixtures (no register / no allowlist write / no TTY). |
| D246 | P15k (informal long-tail) ports **outbound register idempotence** key selection + delivery-record / queue-full / HTTP-class log shapes over fixtures (no manager wire / no HTTP send / no worker). |
| D247 | P15l (informal long-tail) ports **hook_callback_timeout** resolve/clamp + **VALID_MIDDLEWARE** / track-callback admit + suppression deadline helpers over fixtures (no invoke / no register / no workers). |
| D248 | P15m (informal long-tail) ports **request-middleware result/trace shaping** over fixture returns + timeout bookkeeping edges (running/timeout/suppress/clear/cap warnings) without invoke_middleware / workers. |
| D249 | P15n (informal long-tail) ports **execution-middleware next_call single-use gate** + failure-report surface typography (Middleware/Event/Hook) over fixtures (no invoke / no workers). |
| D250 | P15o (informal long-tail) ports **has_middleware / has_hook** + middleware compose / **PlanDispatchEvent** empty-chain & event-bus drop gates over fixtures (no invoke / no queue worker). |
| D251 | P15p (informal long-tail) ports **PlanEmitEvent** / **AdmitSubscribeEvent** + **PlanDeliverEvent** / idle-predicate empty-chain helpers over fixtures (no enqueue / no invoke / no worker). |
| D252 | P15q (informal long-tail) ports **ComposeHookCallbackOutcomes** / **PlanInvokeHook** + **RemoveCallbackFromBag** / **RestoreValue** / **PlanUnloadScoped** empty-chain helpers (no invoke / no dispose write). |
| D253 | P15r (informal long-tail) ports **PlanTrackRegistration** / **PlanTrackCallback** / **ContextReferenceShouldReclaim** + registrar typography / **PlanEvictStalePersistent** (no dispose write / no invoke). |
| D254 | P15s (informal long-tail) ports **PlanTrackMappingEntry** / **ApplyMappingEntryRestore** + system-prompt/approval/context-engine admit & clash typography (no register write / no dispose). |
| D255 | P15t (informal long-tail) ports **AdmitRegisterCommand** / tool-override + MCP allowlist admit & **NormalizeMCPEnvelope** (no register write / no MCP call). |
| D256 | P15u (informal long-tail) ports **PlanGetConfig** / **HasPluginEnabled** + locale/platform/slack handler admit typography (no register write / no config write). |
| D257 | P15v (informal long-tail) ports **AdmitRedactionPatterns** + dashboard/scoped-provider/aux-inherit admit typography (no register write / no matcher rebuild). |
| D258 | P15w (informal long-tail) ports **PlatformActions** gate/envelope + pinned-update/adopt refuse + state-quota typography (no adapter invoke / no pull / no write). |
| D259 | P15x (informal long-tail) ports **PlanTrustUpdateURL** + **PlanCatalogRepinGate** refuse/success typography (no sidecar write / no clone / no pull / no consent UI). |
| D260 | P15y (informal long-tail) ports **PlanUpdateAll** skip/movable reason typography + update-all CLI refuse/summary lines (no apply / no pull / no TTY). |
| D261 | P15z (informal long-tail) ports **PlanUpdateOneOutcome** old..new / not-applied refuse + PlatformActions audit edges (no apply / no adapter invoke). |
| D262 | P16a (informal long-tail) ports **MapUnattendedApplyResult** / **ScanBlockedResult** + fixture **BuildPluginActivationSummary** / **FindActivation** (no apply / no live load). |
| D263 | P16b (informal long-tail) ports **PlanGoLiveAttach/Outcome** + dashboard_update response field shaping (no MCP connect / no discover / no pull). |
| D264 | P16c (informal long-tail) ports **PlanPluginUpdateLockAdmit** / **PlanUnattendedGate** + python_dependency_summary / serve-backend fail-closed codes (no lock write / no install). |
| D265 | P16d (informal long-tail) ports **PlanClearPluginBytecode** + clone-timeout warning typography + missing-env prompt skip/save lines (no delete / no .env write / no TTY). |
| D266 | P16e (informal long-tail) ports **PlanCopyExampleFiles** / **PlanDisplayAfterInstall** + provider-folder / outside-link refuse typography (no copy / no panel I/O). |
| D267 | P16f (informal long-tail) ports **ManifestVersionError** / insecure clone warnings + **PlanOfferSettingsAfterInstall** brief skip (no editor / no clone). |
| D268 | P16g (informal long-tail) ports **PlanConsentPythonDeps** refuse codes + inspect insecure payload shaping + **PlanOfferSettingsPanelLines** (no install / no clone / no editor). |
| D269 | P16h (informal long-tail) ports inspected-sha / source-moved refuse + known-issue warnings + scan-decision typography (no clone / no TTY / no scan body). |
| D270 | P16i (informal long-tail) ports install already-exists / enable-refused envelopes + InstallPhase IDs (no install / no admission write). |
| D271 | P16j (informal long-tail) ports update-one console + reclone output + preserve-user refuse typography (no pull / no carry / no write). |
| D272 | P16k (informal long-tail) ports enable/disable/remove typography + legacy relay refuse (no enable / disable / remove write). |
| D273 | P16l (informal long-tail) ports desktop install/remove refuse envelopes + auto-update state fixture (no clone / publish / delete / config write). |
| D274 | P16m (informal long-tail) ports pack show/install CLI typography + toggle non-TTY admit (no pack install / no toggle write). |
| D275 | P16n (informal long-tail) ports update-prepare refuses + git-pull autostash outcome typography (no pull / stash / clone). |
| D276 | P16o (informal long-tail) ports deps-refresh refuses + autostash/publish decline typography (no install / stash / sync_venv). |
| D277 | P16p (informal long-tail) ports capability consent typography + ScrubGitURL (no grant write / no TTY). |
| D278 | P16q (informal long-tail) ports checkout-exact refuse typography + --ref SHA normalize (no clone / fetch / write). |
| D279 | P16r (informal long-tail) ports hermes update_contract refuse typography + update CLI exit-70 (no stamp read / no receipt write / no apply). |
| D280 | P16s (informal long-tail) ports subdirectory checkout refuse + install-metadata lock timeout + sparse pattern (no clone / lock / write). |
| D281 | P16t (informal long-tail) ports clone argv / autostash message fixtures + top-level mutator exit-70 (no clone / stash / install). |
| D282 | P16u (informal long-tail) ports install post-enable refuse/prompt typography + setup/login/model/skills exit-70 (no enable / no deps / no TTY). |
| D283 | P16v (informal long-tail) ports install manifest/readable refuse typography + tools/profile/webhook/sessions/gateway/mcp exit-70 (no read / chmod / install). |
| D284 | P16w (informal long-tail) ports publish failure_class / recorded-install source + memory/skills browse exit-70 (no publish / no metrics / no install). |
| D285 | P16x (informal long-tail) ports scan-admit policy typography (pattern-id only) + skills inspect/mcp remove exit-70 (no scan body / no install). |

### D193 — P13j: capability grant/pending read helpers over fixture entries (2026-12-06)
- Ported official `granted_capabilities` / `_legacy_gate_set` / `plugin_capability_granted` /
  `consent_hash` / `pending_capabilities` / `declared_set_changed` as pure helpers over an
  explicit `plugins.entries.<id>` fixture map (no `load_config`, no `~/.hermes`, no writes).
- `record_consent` and `plugins capabilities` consent/grant UI remain unimplemented (exit 70).
- Evidence: `internal/plugins/p13j_capability_grant_test.go`, `p13j_capability_grant_load_test.go`.

### D194 — P13k: portable naming + tree_key/skip-dir exports (2026-12-06)
- Ported official `plugins_manifest._portable_slug` / `_portable_data_namespace` /
  `portable_mcp_server_name` / `_display_author` as pure helpers (fixture goldens).
- Exported `TreeKey` / `IsSkippedPluginDir` matching `plugin_identity.tree_key` /
  `is_skipped_plugin_dir` (discover already used the same skip rules unexported).
- No PLUGIN_DATA mkdir, no config write, no consent UI, no live catalog.
- Evidence: `p13k_portable_names_test.go`, `p13k_portable_names_load_test.go`.

### D195 — P13l: config_keys, settings schema warnings, load order (2026-12-06)
- Ported official `_config_key_path` / `manifest_config_keys` / `validate_config_schema` /
  `resolve_plugin_load_order` / `_dependency_entry` as pure helpers.
- Settings-vs-schema warnings match official typography (`plugins.entries.<id>.settings…`).
- Load order: dep-before-dependent, alphabetical ties; cycle → alphabetical fallback.
- No plugin import/enable, no config write, no mkdir PLUGIN_DATA.
- Evidence: `p13l_config_load_order_test.go`, `p13l_config_load_order_load_test.go`.

### D196 — P13m: manifest kind detection + requires_hermes error typography (2026-12-06)
- Ported official `_detect_kind_from_source` / `_manifest_kind` (fixture source text) /
  `_VALID_PLUGIN_KINDS` normalize + unknown-kind warning typography /
  `requires_hermes_error` / `_env_name_list` / `manifest_key`.
- Auto-detect exclusive/model-provider only when kind undeclared; explicit
  `kind: standalone` stays standalone (official rule).
- `RequiresHermesError` takes explicit running version (no `version_info` / no home probe).
- Evidence: `p13m_manifest_kind_test.go`, `p13m_manifest_kind_load_test.go`.

### D197 — P13n: plugin settings/state key validation + nested helpers (2026-12-06)
- Ported official `_plugin_relative_segments` / `_nested_plugin_value` /
  `_nested_plugin_mapping` / `_plugin_settings_entry` / `PluginState._validate_key` /
  `_plugin_data_namespace` / quota constant as pure helpers.
- Official ValueError typography preserved for relative settings keys and state keys.
- `show` settings-key gate now shares `PluginRelativeSegments`.
- No config write, no PLUGIN_DATA mkdir, no consent UI.
- Evidence: `p13n_settings_state_test.go`, `p13n_settings_state_load_test.go`.

### D198 — P13o: activation/reload hints + repo/desktop naming (2026-12-06)
- Ported official `gateway_reload_hint` / `dependency_restart_hint` / `activation_hint`
  as pure helpers over fixture maps (gatewayPresent / installedInSelectedEnv injected;
  no pid/service/env probe).
- Ported `_repo_name_from_url` / `_desktop_folder_name` naming helpers (no git/clone).
- Evidence: `p13o_activation_hints_test.go`, `p13o_activation_hints_load_test.go`.

### D199 — P13p: live_notice + known manifest fields (2026-12-06)
- Ported official `live_notice` / `_tool_prefix` over fixture activation maps
  (reuses `mcp.SanitizeNameComponent`; no MCP connect).
- Ported `_KNOWN_MANIFEST_FIELDS` unknown-field warning typography +
  `SUPPORTED_MANIFEST_VERSION` / manifest_version int normalize.
- Evidence: `p13p_live_notice_test.go`, `p13p_live_notice_load_test.go`.

### D200 — P13q: ResolveGitURL + sanitize name + clone/unknown messages (2026-12-06)
- Ported official `_resolve_git_url` (GitHub browser URL / owner/repo / #subdir /
  `.git/` boundary) with no network.
- Ported `_sanitize_plugin_name` stay-inside check over fixture pluginsDir
  (Clean/Rel; no symlink follow / no mkdir).
- Ported `_clone_failure_message` / `_unknown_plugin_message` typography +
  clone timeout constants/clamp/hint; `LeftCoreMovedInstallHint` is a home-free
  stand-in for moved_plugin_hint (catalog plugin id only).
- Evidence: `p13q_git_url_test.go`, `p13q_git_url_load_test.go`.

### D201 — P13r: selection ApplyActivation + subdir/env/refuse helpers (2026-12-06)
- Ported official `_discard_key_and_leaf` / `_apply_activation` / `_plugin_aliases`
  (identity-only, no live discover) as in-memory set helpers — no config write.
- Ported `_resolve_subdir_within` escape/missing/not-dir typography over fixtures.
- Ported `_looks_like_plugin_dir` / portable/native manifest probes; `requires_env`
  normalize + missing specs against an explicit env map (no `~/.hermes/.env`).
- Ported `refuse_if_installed_removed` message + `_preserved_files_note`.
- Evidence: `p13r_selection_subdir_test.go`, `p13r_selection_subdir_load_test.go`.

### D202 — P13s: catalog name + surface delta + preserve classify (2026-12-06)
- Ported official `looks_like_catalog_name`, `raise_if_removed` install-block
  typography, `resolve_catalog_name` not-found message, incompatible Hermes
  refuse sentence, `surface_delta` / `surface_delta_lines` /
  `RepinConsentRequired` message, `_skip_preserve` /
  `_revision_owned_without_git`.
- No catalog install refuse write path, no repin, no git, no sidecar write.
- Evidence: `p13s_catalog_surface_test.go`, `p13s_catalog_surface_load_test.go`.

### D203 — P13t: detect_components + plugins mutator exit-70 stubs (2026-12-06)
- Ported official `detect_components` / `_yaml_ships_agent_payload` /
  `_read_manifest` (size/symlink gate) / `_failure` / `_is_portable_plugin_dir` /
  `_tri_state_flag` / `_ask_yes` as fixture-safe helpers (no git/clone/import).
- Automated exit 70 for `plugins doctor|remove|config|pack show|check-updates|
  auto-update|idle-tasks` (install/enable/etc. already covered).
- Evidence: `p13t_detect_components_test.go`, `p13t_detect_components_load_test.go`,
  `internal/cli/p13t_cli_test.go`.

### D204 — P13u: settings display typography (humanize/display/missing) (2026-12-06)
- Ported official `humanize_key` / `display_value` / `_row` / `_missing_required` /
  `parse_json_value` / `_field_type` / `secret_env_name` as pure helpers.
- Masked/secret fields never echo stored values (set / not set only).
- No `save_plugin_setting`, no interactive editor, no `.env` / config write.
- Evidence: `p13u_settings_display_test.go`, `p13u_settings_display_load_test.go`.

### D205 — P13v: plugin pack parse + config-seed forbidden-key gates (2026-12-06)
- Ported official `parse_pack` / `validate_config_seed` / `_forbidden_key_reason` /
  `_first_forbidden_key` / `_strip_forbidden_keys` / exact-SHA ref gate /
  non-https pack URL refuse as pure helpers over fixture YAML text.
- Secret-shaped keys refused by key name only (messages name the key, never a value).
- No `load_pack` network fetch, no pack install/export write path.
- Evidence: `p13v_plugin_packs_test.go`, `p13v_plugin_packs_load_test.go`.

### D206 — P13w: pack review lines + fixture catalog resolve (2026-12-06)
- Ported official `_source_to_repo_subdir`, `resolve_pack_plugins` (fixture catalog
  map only), and `render_pack_review` as plain-text `PackReviewLines`.
- Provenance export entry/warning typography from fixture metadata fields
  (no home scan / no load_config / no network).
- Evidence: `p13w_pack_review_test.go`, `p13w_pack_review_load_test.go`.

### D207 — P13x: OAuth declare notice/surface + settings fields builder (2026-12-06)
- Ported official `parse_oauth_clients` / `oauth_notice` / `oauth_surface` as
  declaration helpers (Hermes-owned env names injected; full registry probe /
  deep admission leftover). Static validate still fail-closes on declared oauth.
- Ported `plugin_settings_fields` shape over explicit schema + settings + env
  presence maps — secret fields never carry values (masked + has_value only).
- Automated exit 70 for `plugins trust-update-url`.
- Evidence: `p13x_oauth_settings_test.go`, `p13x_oauth_settings_load_test.go`,
  `TestPluginsTrustUpdateURLExit70`.

### D208 — P13y: Sign-in notice join + updates readonly helpers (2026-12-06)
- Ported official `requires_auth_notice` as `RequiresAuthNotice` /
  `FormatSignInFromManifest` (providers clause + `oauth_notice`; declaration
  typography only — no live auth / PKCE / grants). `plugins show` Sign-in now
  includes OAuth declaration when present.
- Ported read-only `https_update_url`, `parse_feed_yml`, `_self_cloned_next_step`,
  update_url mismatch / `held_for_newer_hermes` typography, and a versionTuple
  `VersionIsNewer` (invalid → unknown). No network fetch, no git, no install.
- Evidence: `p13y_signin_updates_test.go` (5 tests).

### D209 — P13z: check_local_provenance + check-updates status typography (2026-12-06)
- Ported official `check_local_provenance` as `CheckLocalProvenance` over
  fixture `LocalProvenance` (klass/row/claimed update_url/linked flags).
  Covers manual / drift / self-cloned / pinned / new-url trust / mismatch
  (including Python `None` when claim absent) reasons; `CheckResult.ToJSON`.
- Ported non-TTY check-updates Status column + footer helpers. CLI
  `plugins check-updates` remains exit 70 (no live `run_checks`).
- Evidence: `p13z_check_local_test.go` (4 tests).

### D210 — P14a: check_provenanced injected + check-updates table rows (2026-12-06)
- Ported official `check_provenanced` as `CheckProvenanced` over fixture
  `LocalProvenance` with injectable feed fetch, ls-remote, and catalog probe.
  Local pre-branches (trusting/pinned/manual) short-circuit before injectables;
  feed SHA vs revision, semantic version compare, ls-remote, and catalog
  removed/unavailable/update typography covered. No live network or git.
- Ported `FormatCheckUpdateRow` / `FormatCheckUpdateTable` for non-TTY listing
  assembly. CLI remains exit 70.
- Evidence: `p14a_check_provenanced_test.go` (5 tests).

### D211 — P14b: pip check + cadence + unattended hold typography (2026-12-06)
- Ported official `check_pip_plugins` with injectable entry points,
  installed_version, and pypi_latest (no importlib / no live PyPI).
- Ported cadence read helpers: install fingerprint, interval/due/auto_apply
  over injected values, and `cached_git_updates` over fixture rows (no
  results.json write; no marker mkdir).
- Ported unattended hold reason (`HELD_WITH_REF` / `held_with_ref`) and
  `summary_lines` / slash usage/state typography. No apply/pull/config write.
- Evidence: `p14b_pip_cadence_hold_test.go` (3 tests).

### D212 — P14c: catalog_pins_behind + idle next_due + slash readonly (2026-12-06)
- Ported `catalog_pins_behind` / report-after-update print lines over fixture
  sidecar rows + injected catalog name→sha (skips held --ref). No marker clear.
- Ported idle-task registration error typography, `BaseIdleState` /
  `ParseIdleStateJSON` / `NextDueISO` / list & pause message helpers. No
  execute, no state write, no PLUGIN_DATA mkdir.
- Ported `PluginsSlashReadonly` for update misuse / auto-update usage / state
  read; bare update and on|off write remain leftover (nil).
- Evidence: `p14c_pins_idle_slash_test.go` (3 tests).

### D213 — P14d: idle _due readonly + idle-tasks exit70 variants (2026-12-06)
- Ported official `_due` / `interval_due` as `IdleDueReadonly` /
  `IntervalDueReadonly` / `IdleRunGateReadonly` with injected `now`.
  Missing last_run_at on the defer path reports `WouldSeed` + official
  seed_summary without writing state. Immediate + nil last → due.
- Ported `FormatIdleTaskDetailLine` and automated exit 70 for idle-tasks
  list/pause/resume CLI variants.
- Evidence: `p14d_idle_due_test.go` (3), `p14d_cli_test.go` (1).

### D214 — P14e: IdleTaskFence stub + plugins unknown/mutator refuse (2026-12-06)
- Ported official IdleTaskFence start/recording/close/stop semantics as
  `IdleTaskFence` without spawning workers or writing state. Recording after
  close yields abandon status `abandoned at shutdown, not recorded`.
- Ported shutdown warning typography and fixture-only claim abandoned-by-age
  (no lock files). CLI: unknown `plugins upgrade` Did-you-mean + other
  mutators stay refuse (exit 70 or argparse exit 2).
- Evidence: `p14e_idle_fence_test.go` (3), `p14e_cli_test.go` (1).

### D215 — P14f: BuildIdleTaskSpec + update flag typography (2026-12-06)
- Ported official `build_idle_task_spec` as `BuildIdleTaskSpec` (name/first_run/
  numbers/finite/floor) plus registry key, relative state/lock paths,
  `IdleTaskRun`, summary/error boundary trims. No register, exec, or mkdir.
- Ported update `--yes`/`--force` refuse strings, unknown-action line,
  auto-update CLI cadence (including check_hours=0), slash `autoupdate` alias.
- Automated refuse for plugins check/rm/uninstall/autoupdate/configure/settings.
- Evidence: `p14f_idle_spec_flags_test.go` (3), `p14f_cli_test.go` (1).

### D216 — P14g: claim owner JSON + slash dispatch mutates flag (2026-12-06)
- Ported official claim owner record shape (`ParseClaimOwnerJSON`,
  `ClaimOwnerMap`) and `_owner_alive` / `_abandoned` / `release_run` unlink
  decisions with injected machine/pid/image/live-start (no /proc, no lock
  write/unlink).
- Ported `PluginsSlashDispatch` to mark bare update / auto-update on|off as
  mutating leftovers. Automated doctor/pack refuse (exit 70 or argparse 2).
- Evidence: `p14g_claim_owner_test.go` (3), `p14g_cli_test.go` (1).

### D217 — P14h: /plugins slash list typography (2026-12-06)
- Ported official `/plugins` glance strings from en.yaml (`none_installed`,
  install/drop hints, user header, ✓/✗/○ rows, bundled more, enable hint,
  system error) as `FormatSlashPluginsList` over fixture `SlashPluginRow`s.
  `SlashPluginsRoute` lists when bare; update/auto-update still via
  `PluginsSlashDispatch` (mutating leftover). No discover_plugins.
- Automated capabilities / --grant/--revoke refuse (exit 70 or argparse 2).
- Evidence: `p14h_slash_plugins_list_test.go` (4), `p14h_cli_test.go` (1).

### D218 — P14i: slash /plugins wired to SlashPluginsRoute (2026-12-06)
- Registered `plugins` in slash `implemented` map. `cmdPlugins` calls
  `SlashPluginsRoute` with `Env.PluginRows` / `BundledPluginCount` /
  `HomeDisplay` / auto-update injectables. Bare list works; mutating
  update/auto-update on|off return official unimplemented leftover
  typography; auto-update status (no args) prints the cadence line.
- No discover_plugins, no plugin manager, no enable/disable/apply.
- Evidence: `p14i_plugins_slash_test.go` (2), `p14i_cli_test.go` (1).

### D219 — P14j: SlashPluginRowsFromEntries + BindPluginRows (2026-12-06)
- Ported conversion from already-discovered `[]Entry` into `SlashPluginRow`
  via official `Status()` and user/bundled split; optional injected
  `LoadedPluginInfo` for tools/hooks/commands/error bits (no manager).
- `Env.BindPluginRows` fills slash Env for `/plugins` Dispatch. Does not
  scan disk itself; tests supply entries from existing DiscoverUser.
- Evidence: `p14j_slash_rows_from_entries_test.go` (1),
  `p14j_bind_plugin_rows_test.go` (1).

### D220 — P14k: CLI slash Env binds DiscoverAll into /plugins (2026-12-06)
- `buildSlashEnv` calls `fillSlashPlugins`: existing `DiscoverAll(home)` +
  enabled/disabled/active from config → `Env.BindPluginRows`. Also reads
  `plugins.auto_apply` / `auto_update_check_hours` for status typography.
- Fixed `CheckIntervalHours` to accept YAML `int64`/`int32` (was falling
  through to default 24).
- Evidence: `TestOneshotPluginsSlashBindsDiscoverAll`; cadence int64 assert.

### D221 — P14l: aux-task entry validation + more mutator exit-70 (2026-12-06)
- Ported `build_auxiliary_task_entry` as `BuildAuxiliaryTaskEntry`: ValueError
  typography (!r), builtin key refuse, collision refuse, bad inherit_from
  cleared (no logger). Static BuiltinAuxTaskKeys / InheritableCoreBlocks.
  No register / no plugin manager / no config write.
- Automated refuse for bare `plugins` (toggle), `plugins update`,
  `auto-update on|off`, `plugins config` (exit 70 or argparse 2).
- Evidence: `TestBuildAuxiliaryTaskEntryValidation`,
  `TestPluginsToggleAndUpdateAllStayExit70`.

### D222 — P14m: session-env validation + hook-source shape (2026-12-06)
- Ported `ValidateSessionEnvNames`, `SessionEnvKey`, `SessionEnvClashReason`,
  `FindSessionEnvClash` from plugins_session_env (admission + clash only;
  no resolver call, no lock, no registration).
- Ported `HookSourceOf` from plugins_ledger._hook_source_of: empty source →
  ok=false; else (name, cleaned/abs path). No import/exec of plugin modules.
- Evidence: `TestValidateSessionEnvNames`, `TestSessionEnvKeyAndClash`,
  `TestHookSourceOfShape`.

### D223 — P14n: PluginRegistration dispose + abandoned-load guard (2026-12-06)
- Ported PluginRegistration Active/Dispose (release once; onDispose after;
  nil-safe). In-process only — no host registry / disk / manager.
- Ported AbandonedLoadIgnoredWarning typography, ShouldIgnoreRegistrar gate,
  IsRegistrarSurfaceName + RegistrarGuardNames (sorted unique register_*/
  subscribe/on_unload from a fixture surface list). No live MRO wrap.
- Evidence: `TestPluginRegistrationDisposeIdempotent`,
  `TestAbandonedLoadGuardTypography`.

### D224 — P14o: HermesHomeKey + ownership-ledger forget shape (2026-12-06)
- Ported hermes_home_key as HermesHomeKey (resolve+cache existing dirs;
  lenient uncached missing; ResetHermesHomeKeyCache for tests).
- Ported _forget_registrations / _remove_identity / active persistent filter /
  evict-stale selection + eviction info line; LoadErrorText SystemExit
  typography; DistName requirement token. Forget does not Dispose.
- ManifestKey already existed (P13m); thin ManifestKeyFromParts alias only.
- Evidence: `TestHermesHomeKeyResolveAndCache`, `TestForgetRegistrationsAndEvict`,
  `TestLoadErrorTextAndDistName`.

### D225 — P14p: restore-mapping + bare-module scope digest (2026-12-06)
- Ported _restore_mapping / _remove_name_if_unowned over fixture maps/slices.
- Ported directory module naming: ManifestSlug, BarePluginModuleName,
  ScopeKeyDigest, DirectoryModuleName (claim map), PolicyModuleName,
  AgentPluginDisabledWarning. No sys.modules / import / exec.
- Evidence: `TestRestoreMappingAndRemoveNameIfUnowned`,
  `TestDirectoryModuleNameScopeDigest`.

### D226 — P14q: publish staged + missing __init__.py typography (2026-12-06)
- Extended PluginRegistration with WithPublish / HasPublish.
- Ported _publish_staged_registrations selection: active + publish set;
  PublishStagedRegistrations invokes injected callbacks then clears staged.
  In-process only — no host registry / import.
- Ported FileNotFoundError typography MissingInitPyError / RequireInitPy
  (fixture TESTONLY dirs; does not import).
- Evidence: `TestPublishStagedRegistrationsSelection`,
  `TestMissingInitPyTypography`.

### D227 — P14r: dual-kind fallback hooks + unload collect (2026-12-06)
- Ported HookSource / DropFallbackHooks / MemoryHookSourceOwned /
  AppendFallbackHook / NewInertFallbackHandle from plugins_ledger dual-kind
  memory hook path. Fixture maps only; Dispose in-process handles.
- Ported UnloadTargetKeys, CollectTargetedUnloadRegistrations,
  DisposeRegistrations (reverse), FailedUnloadRegistrationWarning.
- No import/exec, no live manager unload of host registries.
- Evidence: `TestDropFallbackHooksDisposesGroup`,
  `TestMemoryHookOwnedAndInertHandle`, `TestUnloadTargetKeysAndDisposeOrder`.

### D228 — P14s: resolve_plugin_key + preledger unload-all selection (2026-12-06)
- Ported ResolvePluginKey / ResolvePluginKeyFromLoaded (ManifestKey-based).
- Ported LedgerToolNames, PreledgerToolNames, SelectPersistentCarryover,
  WouldClearAfterUnloadAll (name list only), plus unload debug typography
  for tools.registry unavailable / tool deregister failed.
- Does not call tools.registry, platform_registry, or clear live containers.
- Evidence: `TestResolvePluginKeyVariants`, `TestPreledgerToolNamesAndCarryover`.

### D229 — P14t: hook-timeout gate + skill/inject typography (2026-12-06)
- Ported ShouldSkipHookCallback / RecordHookAbandoned / ReleaseHookGate over
  fixture HookTimeoutState; skip/timeout/abandoned-cap/worker-start warnings.
  No worker threads.
- Ported ValidateSkillName, SkillQualifiedName, RequireSkillMD, skill clash /
  owners helpers; inject_message warning typography. No register / no inject.
- Evidence: `TestShouldSkipHookCallbackSelection`,
  `TestValidateSkillNameAndInjectWarnings`.

### D230 — P14u: hook call identity + failure dedupe + blueprint warnings (2026-12-06)
- Ported HookCallIdentity, HookUsesCallbackTimeout, bounded/fail-closed/
  caller-thread allowlists, PreToolCallTimeoutBlockMessage.
- Ported MakeHookFailureKey / ShouldReportHookFailure + first/repeat
  typography; PolicyErrorBlockMessage; AutomationBlueprint reject/duplicate
  warnings. No worker threads / no register / no inject.
- Evidence: `TestHookCallIdentityAndTimeoutUse`,
  `TestHookFailureDedupeAndBlueprintWarnings`.

### D231 — P14v: system-prompt section framing + stream-holding hook (2026-12-06)
- Ported IsValidSystemPromptSectionID / FormatSystemPromptSection(s),
  budget constants, SelectPromptSectionsWithinBudget + skip warnings.
- Ported StreamHoldingHook / IsStreamHoldingHook /
  HoldsStreamFromRegistrations over fixture registrations.
- No section register, no live manager, no prompt injection into sessions.
- Evidence: `TestSystemPromptSectionIDAndFormat`,
  `TestSelectPromptSectionsBudgetAndStreamHold`.

### D232 — P14w: prompt-section admit skips + event emit gates (2026-12-06)
- Ported AdmitPromptSectionText (resolved value only — no callable exec) plus
  raised/marker/max_chars/type skip typography.
- Ported HermesEventNamespace, depth/pending caps + drop warnings,
  ValidateEmitEventName (invalid / namespaced refuse), payload/subscribe
  error typography. No event dispatch / worker queue.
- Evidence: `TestAdmitPromptSectionTextSkips`, `TestValidateEmitEventAndCaps`.

### D233 — P14x: hook kwargs narrowing + subscribe helpers (2026-12-06)
- Ported HookCallbackKwargs over fixture ParamSpec (VAR_KEYWORD / narrow /
  un-introspectable); EnsureTelemetrySchemaVersion; PluginCommandAwaitTimeoutError.
- Ported AppendEventSubscription / RemovePluginSubscriptions,
  EventSubscriberMustBeCallable, QualifyPluginEvent. Fixture maps only.
- Evidence: `TestHookCallbackKwargsNarrowing`, `TestTelemetryAndSubscriptions`.

### D234 — P14y: fail-closed blocks + held_transforms selection (2026-12-06)
- Ported PreToolCallTimeoutBlockDirective / PolicyErrorBlockDirective /
  FailClosedBlockOnSkip|Raise; HoldStreamIgnoredWarning /
  ShouldApplyHoldStream; SelectHeldTransformIDs; FirstHeldTransformRewrite;
  AsyncHookTimedOutWarning. No live hook invoke / no manager.
- Evidence: `TestFailClosedBlockDirectives`, `TestHeldStreamSelectionAndRewrite`.

### D235 — P14z: VALID_HOOKS + pre_llm_call result shapes (2026-12-06)
- Ported ValidHooks (50), IsValidHookName, UnknownHookWarning,
  PluginRegisteredDebug.
- Ported InterpretPreLlmCallResult / CollectPreLlmCallEffects,
  ParsePreLlmCallShellShape / ShellBlockMessage. No hook invoke, no spill.
- Evidence: `TestValidHooksUnknownWarning`, `TestPreLlmCallResultShapes`.
- Next informal continues as **P15a** (letter rollover; not a formal PLAN stage).

### D236 — P15a: pre_gateway_dispatch + pre_verify result shapes (2026-12-06)
- Ported InterpretPreGatewayDispatchResult / ApplyPreGatewayDispatchResults
  plus skip/invocation-failed typography. No MessageEvent mutation / no ainvoke.
- Ported ParsePreVerifyContinue / FirstPreVerifyContinueMessage /
  ParsePreVerifyShellShape (Hermes continue + Claude decision:block → continue).
- Evidence: `TestPreGatewayDispatchShapes`, `TestPreVerifyContinueDialects`.

### D237 — P15b: pre_tool_call approve/modify + API error classification sanitize (2026-12-06)
- Ported ParsePreToolCallShellShape (action/decision block+modify dialects; approve
  message/rule_key; Claude decision:approve ignored) and ResolvePreToolCallDirective
  (modify merge accumulate; block > first approve; empty-message block ignored).
- Ported FailoverReasonNames / ParseFailoverReasonName, SanitizeApiErrorClassification
  (first valid wins; hint bools; message[:500]; error_context passthrough) and
  SkippedApiErrorClassificationsWarning. No invoke_hook / no manager / no live API.
- Evidence: `TestParsePreToolCallDialectsAndResolve`, `TestSanitizeApiErrorClassification`.
- Next informal continues as **P15c** (not a formal PLAN stage).

### D238 — P15c: shell hooks parse/evaluate + resolve-block typography (2026-12-06)
- Ported ParseShellHooks / ParseShellHookEntry (timeout clamp, matcher/fail_closed
  ignore rules, SHELL_UNSUPPORTED refuse, unknown-event close-match warnings).
- Ported ParseShellHookResponse routing, EvaluateShellHookResult over fixture
  spawn diags (exit-2 / fail_closed), FailClosedBlockShape.
- Ported ResolveBlockFromDirective / BackCompatDirectiveTuple / BlockMessageOnly
  with fixture ApprovalGateResult (no request_tool_approval / no UI).
- Evidence: `TestParseShellHooksConfigAndEntry`, `TestEvaluateShellHookResultAndResolveBlock`.
- Next informal continues as **P15d** (not a formal PLAN stage).

### D239 — P15d: shell-hook payload + matcher + consent-key helpers (2026-12-06)
- Ported ShellPayloadFields / SerializeShellPayload (fixture cwd/profile/kanban;
  top-level vs extra key split). No Path.cwd / profile lookup / spawn.
- Ported CompileToolMatcher + MatchesTool (fullmatch; invalid → literal warning).
- Ported ShellHookRegistrationKey, ShellHookEntryMatches, ApprovedPairs,
  IsAllowlistedConsented, ResolveEffectiveAccept, ParseAllowlistFixture.
  No allowlist write / no consent prompt / no flock.
- Evidence: `TestShellPayloadFieldsAndSerialize`, `TestMatchesToolAndConsentKeys`.
- Next informal continues as **P15e** (not a formal PLAN stage).

### D240 — P15e: outbound webhook target parse + HMAC header helpers (2026-12-06)
- Ported ParseOutboundWebhookTarget(s): http(s) URL gate, plain-http warning,
  VALID_HOOKS event filter, matcher ignore unless tool-scoped, timeout clamp [1,60],
  secret_env/secret resolution via fixture Env (HasSecret only in assertions).
- Ported SerializeOutboundWebhookPayload, BuildOutboundDeliveryHeaders,
  OutboundHMACSignatureHeader, OutboundTargetShouldFire (shared CompileToolMatcher),
  OutboundRegistrationKey. No queue/worker/HTTP send.
- Evidence: `TestParseOutboundWebhookTargets`, `TestOutboundPayloadHeadersAndMatcher`.
- Next informal continues as **P15f** (not a formal PLAN stage).

### D241 — P15f: safe-mode skip gates + hooks list typography + exit-70 (2026-12-06)
- Ported IsTruthyValue / EnvVarEnabledFixture; DecideShellHookRegistration /
  DecideOutboundRegistration (safe_worker / HERMES_SAFE_MODE / non-dict / no-targets)
  with official skip messages; callback pre-gates; host-feature typography.
- Ported hooks list format helpers (empty banner, matcher part, allowlisted status,
  outbound signed/UNSIGNED blocks, register info log shapes). No config load / no register.
- Automated exit 70 for `hermes hooks` / list / doctor / test / revoke leftovers.
- Evidence: `TestSafeModeRegistrationGatesAndTruthy`, `TestHooksListTypography`,
  `TestHooksMutatorsStayExit70`.
- Next informal continues as **P15g** (not a formal PLAN stage).

### D242 — P15g: hooks doctor/test/revoke typography (2026-12-06)
- Ported DoctorOneLines / MtimeDrift / HooksDoctor* banners over DoctorFixtureState
  (executable / allowlist entry / mtime / smoke diag fixtures). No FS / no spawn.
- Ported HooksTestUnknownEventLines / none-configured / firing header /
  FormatHooksTestRunResult / TruncateDisplay; revoke message helpers;
  DefaultHookTestPayload subset + FilterShellHooksForTest.
- `hermes hooks` CLI remains exit 70 (no wiring that would spawn or write allowlist).
- Evidence: `TestHooksDoctorTypography`, `TestHooksTestRevokeTypography`.
- Next informal continues as **P15h** (not a formal PLAN stage).

### D243 — P15h: default-payload keys + skip/evaluate log shapes (2026-12-06)
- Expanded DefaultHookTestPayload to the official 17-event table; curator path-shaped
  values use TESTONLY- prefixes (assert keys, not home paths). MergeHookTestPayload
  for --for-tool / extra object. No spawn.
- Ported not-allowlisted register/sync warnings, removal-suspended, unregistered /
  auto-approved info, evaluate failed/timeout/exit/blocking + stdout-not-JSON clips,
  outbound serialize-failed warning, skip-logged keys. Allowlist path via fixture home.
- Evidence: `TestDefaultHookTestPayloadKeyCoverage`, `TestShellHookSkipAndEvaluateLogShapes`.
- Next informal continues as **P15i** (not a formal PLAN stage).

### D244 — P15i: consent-prompt typography + gate helpers (2026-12-06)
- Ported ConsentPromptBanner / question / answer accept; ResolveConsentPrompt /
  ResolveConsentGate / SelectConsentedSpecs over fixtures (no input() / no write).
- Ported BuildAllowlistEntryShape, CommandScriptPath (TESTONLY argv), 
  AllowlistPersistFailedWarning, HooksListMtimeDriftWarning, RevokeApprovalsForCommand.
- Fixed HooksRevokeNoteMessage to official "other running processes…restart" wording.
- Evidence: `TestConsentPromptTypographyAndGate`, `TestAllowlistEntryRevokeScriptPathAndLogs`.
- Next informal continues as **P15j** (not a formal PLAN stage).

### D245 — P15j: launch-consent keys + sync selection (2026-12-06)
- Ported ComputeLaunchConsentAdds / MergeLaunchConsentIntoAllowed /
  PruneLaunchConsentNowSaved / PruneLaunchConsentNotConfigured.
- Ported SelectSyncWantedSpecs, SelectNewWireSpecs, ComputeStaleRegistrationKeys,
  ForgetHomeRegistrationKeys, SyncShouldSuspendRemoval, PlanShellHookSync,
  RecordConsentFromConfigFixture. No manager wire / no FS write / no TTY.
- Evidence: `TestLaunchConsentAndSyncSelection`, `TestPlanShellHookSyncAndRecordConsentFixture`.
- Next informal continues as **P15k** (not a formal PLAN stage).

### D246 — P15k: outbound register idempotence + delivery log shapes (2026-12-06)
- Ported PlanOutboundRegister (safe-mode gates + per-(home,event,url) wire selection),
  ForgetOutboundHomeKeys, SelectOutboundEventsToWire.
- Ported BuildOutboundDeliveryRecord; queue-full / crash / redirect / reject / failed
  warnings; ClassifyOutboundHTTPStatus / ShouldRetryOutboundAttempt. No HTTP / no queue worker.
- Evidence: `TestPlanOutboundRegisterIdempotence`, `TestOutboundDeliveryRecordAndLogShapes`.
- Next informal continues as **P15l** (not a formal PLAN stage).

### D247 — P15l: hook_callback_timeout clamp + middleware admit (2026-12-06)
- Ported ResolveHookCallbackTimeout (default 30s; <=0 disables threaded path; <0 /
  non-number → default; >600 clamp) with official warning typography.
- Ported ValidMiddleware / UnknownMiddlewareWarning / AdmitTrackedCallback;
  SetHookSuppressedUntil / SuppressionDeadlineAfterTimeout; MiddlewarePayloadDefaults.
  No invoke_hook / no callback append / no workers.
- Evidence: `TestResolveHookCallbackTimeoutClamp`, `TestMiddlewareValidAndTrackAdmit`.
- Next informal continues as **P15m** (not a formal PLAN stage).

### D248 — P15m: request-middleware trace shaping + timeout bookkeeping (2026-12-06)
- Ported SafeCopyMap / MiddlewareTraceEntry / ApplyRequestChainOverResults /
  ApplyLLMRequestMiddlewareFixture / ApplyToolRequestMiddlewareFixture (relay
  rewrite as fixture source=nemo_relay). No invoke_middleware / no live relay.
- Ported MarkHookRunning / OnHookTimeout / ClearExpiredSuppressions /
  AbandonedCount / SelectSkipWarning; MiddlewareNextCallTwiceError typography.
- Evidence: `TestApplyRequestMiddlewareTraceShaping`, `TestHookTimeoutBookkeepingEdges`.
- Next informal continues as **P15n** (not a formal PLAN stage).

### D249 — P15n: execution next_call gate + failure-report surfaces (2026-12-06)
- Ported ExecutionPayloadKey / TryNextCall (single-use + downstream error) /
  ResolveExecutionCallbackException outcomes; EmptyMiddlewareChainMeansTerminal.
- Ported DecideHookFailureReport / ReportHookFailureLines for Middleware/Event/Hook
  surfaces; ClearHookFailuresReported. No invoke_middleware / no execution chain run.
- Evidence: `TestExecutionNextCallSingleUseGate`, `TestMiddlewareFailureReportTypography`.
- Next informal continues as **P15o** (not a formal PLAN stage).

### D250 — P15o: has_middleware/has_hook + dispatch empty-chain gates (2026-12-06)
- Ported HasMiddleware / HasHook / ShouldShortCircuitRequestMiddleware over
  CallbackBag + safeWorker; ComposeMiddlewareInvokeResults; SafeWorker empty invoke.
- Ported PlanDispatchEvent (depth/pending/queue-full/no-subscribers), 
  SubscriberStillActive, MarkEventPendingDelta, generation mismatch helper.
  No invoke_middleware / no event worker / no queue put.
- Evidence: `TestHasMiddlewareHasHookAndCompose`, `TestPlanDispatchEventAndSubscriptionEdges`.
- Next informal continues as **P15p** (not a formal PLAN stage).

### D251 — P15p: PlanEmit + PlanDeliver empty-chain helpers (2026-12-06)
- Ported PlanEmitEvent (ValidateEmitEventName + payload TypeError + PlanDispatchEvent),
  AdmitSubscribeEvent empty-name gate.
- Ported BuildQueuedEventEnvelope, PlanDeliverEvent (generation silent-drop / still-active
  filter / mid-loop abort / depth set·restore), IsEventGenerationIdle, BumpEventGeneration,
  EventQueueMaxsize. No enqueue / no invoke / no event worker.
- Evidence: `TestPlanEmitEventAndAdmitSubscribe`, `TestPlanDeliverEventAndIdlePredicate`.
- Next informal continues as **P15q** (not a formal PLAN stage).

### D252 — P15q: hook-invoke compose + unload/callback empty-chain (2026-12-06)
- Ported ComposeHookCallbackOutcomes / PlanInvokeHook / IterHookCallbackIDs /
  SafeWorkerInvokeHookReturnsEmpty (skip/raise fail-closed block directives; no spawn).
- Ported RemoveCallbackFromBag, RestoreValue, PlanUnloadScoped (found/keys/regs
  selection only). No invoke / no dispose side effects beyond prior Dispose stubs /
  no enqueue / no write.
- Evidence: `TestComposeHookInvokeAndIter`, `TestRemoveCallbackRestoreAndPlanUnload`.
- Next informal continues as **P15r** (not a formal PLAN stage).

### D253 — P15r: track registration + evict plan empty-chain (2026-12-06)
- Ported PlanTrackRegistration (ownership/order append; persistent skips order),
  PlanTrackCallback (admit + fixture bag append), ContextReferenceShouldReclaim /
  NormalizeContextReferencePrefix.
- Ported WrongTypeRegisterWarning / RefuseRegisterError / OnUnloadMustBeCallableError /
  SpawnTaskExpectsCoroutineError; PlanEvictStalePersistent (select + info lines only).
  No dispose write / no invoke / no enqueue / no live manager.
- Evidence: `TestPlanTrackRegistrationAndCallback`, `TestRegistrarTypographyAndPlanEvict`.
- Next informal continues as **P15s** (not a formal PLAN stage).

### D254 — P15s: mapping-entry plan + section/approval admit (2026-12-06)
- Ported ResolveMappingPrevious / PlanTrackMappingEntry / PlanRegisterEntryDebug /
  ApplyMappingEntryRestore over fixture maps (RestoreMapping unload side; no lease).
- Ported AdmitSystemPromptSection + already-registered/content/position/max_chars
  typography; AdmitApprovalTransportName + builtin/regex/callable/clash typography;
  ContextEngineAlreadyRegisteredWarning / ShouldRefuseSecondContextEngine.
  No register write / no dispose write / no invoke / no live manager.
- Evidence: `TestPlanTrackMappingEntryAndRestore`, `TestSectionApprovalContextAdmitTypography`.
- Next informal continues as **P15t** (not a formal PLAN stage).

### D255 — P15t: command/tool/MCP registrar admit helpers (2026-12-06)
- Ported NormalizeSlashCommandName / AdmitRegisterCommand / argument_mode + busy_policy
  selection; EmptyCommandNameWarning / CommandConflictsBuiltinWarning.
- Ported ToolOverrideAllowed / ToolOverrideDeniedError / ShadowGlobalToolWarning /
  ShouldSkipShadowGlobalTool / RegisteredToolDebug; MCPAllowlistDeniedError /
  ParseMCPAllowlist / MCPServerAllowed / ClampMCPCallTimeout / TruncateMCPResultRaw /
  NormalizeMCPEnvelope. No register write / no MCP call / no dispose / no live manager.
- Evidence: `TestAdmitRegisterCommandAndModes`, `TestToolOverrideMCPAdmitAndEnvelope`.
- Next informal continues as **P15u** (not a formal PLAN stage).

### D256 — P15u: get_config plan + locale/platform/slack admit (2026-12-06)
- Ported RejectedConfigPathWarning / PlanGetConfig (settings→legacy fallback) /
  HasPluginEnabled over fixtures.
- Ported CoreShipsPlatform / ShouldRefuseTrustedInbound / TrustedInboundRefuseError;
  AdmitSlackActionHandler / AdmitPlatformHandlerFactory; NormalizeLanguageID /
  IsLanguageID / AdmitRegisterLocale / LocaleFileSkippedWarning; redaction /
  context-reference / dashboard-auth failure typography. No register write /
  no config write / no dispose / no live manager.
- Evidence: `TestPlanGetConfigAndHasPlugin`, `TestLocalePlatformSlackAdmitTypography`.
- Next informal continues as **P15v** (not a formal PLAN stage).

### D257 — P15v: redaction admit + dashboard/scoped typography (2026-12-06)
- Ported AdmitRedactionPatterns / RedactionPatternStructure / ExtractRedactionLiteralPrefix
  and skip/duplicate/success typography (no matcher rebuild / no register).
- Ported DashboardAuthWrongScopeWarning / RegisteredDashboardAuthInfo /
  RegisteredMemoryProviderDebug / RegisteredContextReferenceInfo;
  ScopedProviderRejectWarning / NormalizeScopedProviderName / PlanScopedProviderAdmit;
  AuxInheritFromIgnoredWarning. No register write / no dispose / no live manager.
- Evidence: `TestDashboardScopedAndAuxInheritTypography`, `TestAdmitRedactionPatterns`.
- Next informal continues as **P15w** (not a formal PLAN stage).

### D258 — P15w: PlatformActions gate + update/adopt refuse typography (2026-12-06)
- Ported PlatformActionErr/OK, capability_not_granted / invalid_argument / gateway_unavailable /
  unknown_platform / adapter_not_registered / adapter_disconnected / unsupported_platform_action
  envelopes; PlanPlatformActionsGate / PlanPlatformActionsVerb over fixtures (no adapter invoke /
  no gateway / no audit I/O).
- Ported PlanPluginsUpdateFlags, PluginsUpdatePinnedRefuse / NotGitRefuse, adopt refuse + success
  typography, PluginStateQuotaExceededError / WouldExceedPluginStateQuota (no git pull / no write /
  no adopt metadata write).
- Evidence: `TestPlatformActionsContractConstants`, `TestPlatformActionErrOKShapes`,
  `TestPlatformActionsCapabilityNotGrantedTypography`, `TestPlanPlatformActionsGate`,
  `TestPlanPlatformActionsVerbFixtureChain`, `TestPlatformActionRequiredAndSupported`,
  `TestPlatformActionAuditLine`, `TestPlanPluginsUpdateFlags`,
  `TestPluginsUpdatePinnedAndNotGitRefuse`, `TestPluginsAdoptRefuseAndSuccessTypography`,
  `TestPluginStateQuotaExceededTypography`.
- Next informal continues as **P15x** (not a formal PLAN stage).

### D259 — P15x: trust-update-url + catalog re-pin refuse typography (2026-12-06)
- Ported TrustUpdateNoProvenanceError / NothingMessage / HTTPSRefuseError / SuccessLines and
  PlanTrustUpdateURL over fixtures (official empty→None compare; https normalize; no sidecar write).
- Ported CatalogNoLongerInCatalogError / CatalogRepinHeldHermesError / AlreadyAtPin / UpdatedToPin /
  CheckingLine / NonInteractiveRefuse / WideningHeader and PlanCatalogRepinGate early refuses
  (missing / removed / at-pin / held / consent_required / would_repin). No clone / no pull /
  no backup write / no consent TTY / no live catalog fetch.
- Evidence: `TestTrustUpdateURLRefuseTypography`, `TestPlanTrustUpdateURL`,
  `TestCatalogRepinRefuseTypography`, `TestPlanCatalogRepinGate`.
- Next informal continues as **P15y** (not a formal PLAN stage).

### D260 — P15y: PlanUpdateAll skip/movable typography (2026-12-06)
- Ported UpdateKindLabel / IsUpdateMovableKlass, PlanUpdateAll over CheckResult fixtures
  (needs_trusting / held-Hermes / held-with-ref / movable catalog|git / pip distribution /
  unknown / pinned-reason / current), plus skip-line / checking / none-to-apply / no-TTY /
  cancelled / confirm / movable-row / _short / summary marks (no apply / no pull / no TTY input).
- Evidence: `TestUpdateKindLabel`, `TestPlanUpdateAllSkipReasonTypography`, `TestPlanUpdateAllBranches`,
  `TestPlanUpdateAllSatisfiedMinHermesIsMovable`, `TestUpdateAllCLITypography`,
  `TestShortUpdateFailureAndSummary`.
- Next informal continues as **P15z** (not a formal PLAN stage).

### D261 — P15z: update-all outcome detail + PlatformActions audit edges (2026-12-06)
- Ported CheckUpdatesTableTitle / UpdateAllPlanTableTitle / Summary header / slash update header /
  FormatUpdateMovedDetail / UpdateOfNotAppliedLine / NotAppliedDetail / no-longer-installed /
  Blocked/Error/Exception lines / PlanUpdateOneOutcome / FormatUpdateAllOutcomesSummary /
  UpdateAllAnyFailed / FormatCheckUpdatesEmptyTable (no apply / no pull / no TTY).
- Ported PlatformActionsActionFailedErr (512 clip) / ProfileUnresolved / NotRouted /
  Discord client+numeric refuses / PlatformActionAuditFromResult (no adapter invoke / no I/O).
- Evidence: `TestUpdateAllTitlesAndMovedDetail`, `TestUpdateNotAppliedAndErrorTypography`,
  `TestPlanUpdateOneOutcome`, `TestFormatUpdateAllOutcomesSummaryAndAnyFailed`,
  `TestPlatformActionsAuditEdges`.
- P15 letter sequence ends; next informal continues as **P16a** (not a formal PLAN stage).

### D262 — P16a: unattended needs_review mapping + fixture activation summary (2026-12-06)
- Ported ScanBlockedResult / ConsentRequiredResult / MapUnattendedApplyResult (held /
  needs_review / failed / updated / current), PluginNoLongerInstalledError /
  ManagedAutoUpdateRefuse, GatewayTransformHooks / BuildPluginActivationSummary /
  FindActivation / DependencyBlockedSummary over fixtures. No apply / no live manager /
  no import probe / no scan re-run / no config write. Threat findings asserted by pattern_id.
- Evidence: `TestScanBlockedResultShape`, `TestConsentRequiredResult`,
  `TestMapUnattendedApplyResult`, `TestUnattendedApplyTypographyExtras`,
  `TestBuildPluginActivationSummaryAndFind`, `TestNeedsReviewFeedsUnattendedSummary`.
- Next informal continues as **P16b** (not a formal PLAN stage).

### D263 — P16b: PlanGoLiveAttach/Outcome + dashboard_update response shaping (2026-12-06)
- Ported PlanGoLiveAttach / PlanGoLiveOutcome (fixture MCP/skills live_now; strip deferred
  mcp_servers), ActivatePluginNowResult / MergeActivateGaps / ApplyGatewayLoadErrorOntoActivation,
  DashboardUpdate not-found/held/pinned/not-git/catalog-OK/git-OK / AlreadyUpToDate /
  ServeBackendActivationFailed (safe error codes only). No discover / no MCP connect /
  no pull / no HTTP / no live load.
- Evidence: `TestPlanGoLiveAttachAndOutcome`, `TestActivatePluginNowResultAndGaps`,
  `TestDashboardUpdateResponseShapes`, `TestActivationHintLiveAndDeferredBranches`.
- Next informal continues as **P16c** (not a formal PLAN stage).

### D264 — P16c: update-lock busy + unattended_gate + deps summary (2026-12-06)
- Ported PluginUpdateLockBusyError / PlanPluginUpdateLockAdmit / lock path naming,
  PlanUnattendedGate / PlanUnattendedSurfaceGate / PlanUnattendedGateFull,
  PlanPythonDependencySummary / PythonDependencyReadWarning, DashboardUpdateBusyResult,
  PlanServeBackendNotify (HTTP code / exception type name only; no bodies). No lock file
  write / no wait / no package install / no HTTP / no discover.
- Evidence: `TestPluginUpdateLockBusyTypography`, `TestPlanUnattendedGate`,
  `TestPlanPythonDependencySummary`, `TestPlanServeBackendNotify`.
- Next informal continues as **P16d** (not a formal PLAN stage).

### D265 — P16d: bytecode clear count + clone-timeout warnings + missing-env prompt lines (2026-12-06)
- Ported PlanClearPluginBytecode / FilterBytecodeCachePaths (count only; no delete),
  ResolveCloneTimeoutSeconds / FromAny + invalid/clamp warning typography,
  MissingEnv prompt header/spec/url/label/interrupt-skip/empty-skip/saved lines /
  PlanMissingEnvPromptStep / MissingEnvNames (no TTY / no .env write). Reuses existing
  CloneFailureMessage for clone-fail typography coverage.
- Evidence: `TestPlanClearPluginBytecode`, `TestResolveCloneTimeoutWarnings`,
  `TestMissingEnvPromptTypography`, `TestCloneFailureMessageTypography`.
- Next informal continues as **P16e** (not a formal PLAN stage).

### D266 — P16e: copy-example / after-install plans + name refuse typography (2026-12-06)
- Ported PlanCopyExampleFiles (created / skip / failed warning; no copy), PlanDisplayAfterInstall
  (brief skip / show-file / default panel body), DashboardAfterInstallPath,
  PlanRefuseProviderPluginsFolder / RefuseProviderPluginsFolderError, PluginOutsideLinkError
  (TESTONLY path fixtures; Rich-escape), SanitizePluginNameErrorLine. Escape errors still omit
  resolved paths. No file copy / no after-install.md read / no install.
- Evidence: `TestPlanCopyExampleFiles`, `TestPlanDisplayAfterInstall`,
  `TestRefuseProviderPluginsFolder`, `TestPluginOutsideLinkAndSanitizeErrorLines`.
- Next informal continues as **P16f** (not a formal PLAN stage).

### D267 — P16f: manifest_version_error + insecure clone + settings offer skip (2026-12-06)
- Ported ManifestVersionError / CheckManifestVersionError (requires_hermes + version ceiling),
  IsInsecureCloneURL / InsecureCloneInstallWarning / InspectWarning / PlanInsecureCloneWarnings /
  CloneProgressLine, PlanOfferSettingsAfterInstall (no-schema / brief-pointer / would_offer) /
  PlanOfferSettingsAnswer (no editor). No clone / no TTY editor / no settings write.
- Evidence: `TestManifestVersionError`, `TestInsecureCloneWarnings`, `TestPlanOfferSettingsAfterInstall`.
- Next informal continues as **P16g** (not a formal PLAN stage).

### D268 — P16g: consent_python_deps refuse + inspect insecure payload + settings panel lines (2026-12-06)
- Ported ConsentRefusal codes (manifest_invalid / non_interactive / deps_declined),
  PlanConsentPythonDeps (+ header/bullets/assume_yes/non-TTY/declined typography; no install),
  NodeDepsHeader/Prompt/Skipped/Warning (no npm), InspectFailurePayload / InspectSuccessPayload /
  PlanInspectSourceEarly (catalog-missing / resolve / removed / no-artifacts / insecure warnings;
  no clone), PlanOfferSettingsPanelLines (SettingsFieldRow + Still needed; secrets set/not set only;
  no editor).
- Evidence: `TestConsentRefusalCodes`, `TestPlanConsentPythonDeps`, `TestNodeDepsTypography`,
  `TestInspectPayloadShaping`, `TestPlanInspectSourceEarly`, `TestPlanOfferSettingsPanelLines`.
- Next informal continues as **P16h** (not a formal PLAN stage).

### D269 — P16h: inspected-sha / source-moved refuse + known-issue + scan-decision typography (2026-12-06)
- Ported KnownIssueWarnings, InspectedPinMismatchError / PluginSourceMovedError /
  PlanInspectedCloneAdmit (pin mismatch / source_moved / passthrough; no clone),
  InstallOperationErrorResult (source_moved envelope), OutsideCatalogLinkError /
  ForeignCheckoutError (TESTONLY path fixtures), ScanDecisionBanner / ScanAnywayPrompt /
  PlanScanDecision (no TTY / no scan report body), CatalogMissingInstallError.
- Evidence: `TestKnownIssueWarnings`, `TestInspectedPinAndSourceMovedTypography`,
  `TestPlanInspectedCloneAdmit`, `TestInstallOperationErrorResult`,
  `TestOutsideCatalogLinkAndForeignCheckout`, `TestScanDecisionTypography`,
  `TestCatalogMissingInstallError`.
- Next informal continues as **P16i** (not a formal PLAN stage).

### D270 — P16i: install already-exists / enable-refused envelopes + InstallPhase (2026-12-06)
- Ported InstallPhase IDs, AlreadyExistsPluginError / AlreadyPinnedPluginError /
  NoDepsActiveReplaceError, EnableRefusedResult / EnablePlacedOKResult,
  DashboardInstallOKResult (missing_env names only; TESTONLY after path; kept_disabled),
  DashboardUpdateScanBlockedResult (pattern_id only), ConsentRequiredWithDeltaLines.
  No install / enable / admission write / clone / scan body.
- Evidence: `TestInstallPhaseIDs`, `TestAlreadyExistsAndPinnedRefuse`,
  `TestEnableRefusedResult`, `TestDashboardInstallOKResult`,
  `TestDashboardUpdateScanBlockedAndConsentDeltaLines`.
- Next informal continues as **P16j** (not a formal PLAN stage).

### D271 — P16j: update-one console + reclone output + preserve-user refuses (2026-12-06)
- Ported UpdateProgressLine / PluginAlreadyUpToDateLine / PluginUpdatedLine /
  NewCapabilitiesReviewHint, PlanRecloneUpdateOutput / ReInstalledFromLine,
  PlanUpdateOneConsoleOutcome, InspectLocalChangesGitUnavailable/Failed,
  CouldNotPreserveUserFilesError / CannotPreserveUserFileError /
  CannotPreserveSymlinkedUserFilesError, LocalEditsNotCarriedWarning /
  PluginRenamedItselfWarning / CatalogUpdateAmbiguousRecordError.
  No pull / re-clone / carry / write / TTY.
- Evidence: `TestUpdateOneConsoleTypography`, `TestPlanRecloneAndUpdateOneOutcome`,
  `TestInspectLocalChangesAndPreserveUser`, `TestRepinLocalEditsAndRenameWarnings`.
- Next informal continues as **P16k** (not a formal PLAN stage).

### D272 — P16k: enable/disable/remove typography + legacy relay refuse (2026-12-06)
- Ported LegacyRelayRemovedRefuse / IsLegacyRelayPluginKey / LegacyRelayPluginKeysFromValues /
  LegacyRelayExportEnvVarNames / ConfiguredLegacyRelayEnvVarNames (key names only),
  PluginEnabled/AlreadyEnabled/Disabled/AlreadyDisabled lines + PlanEnable/DisableConsoleOutcome,
  PluginRemovedCLILine / MemoryProviderResetHint / PlanRemoveCLILines,
  DashboardRemoveBundledRefuse / NotFound / Error / OK envelopes.
  No enable / disable / remove / admission write / gateway reload.
- Evidence: `TestLegacyRelayRefuseAndKeys`, `TestEnableDisableConsoleTypography`,
  `TestRemoveCLIAndDashboardEnvelopes`.
- Next informal continues as **P16l** (not a formal PLAN stage).

### D273 — P16l: desktop install/remove refuse envelopes + auto-update state fixture (2026-12-06)
- Ported PlanCheckedDesktopFolderName / InvalidDesktopFolderNameError,
  DesktopNeedsReviewedCommitError / PlanDesktopInstallRefAdmit /
  DesktopCatalogCommitMovedError / DesktopNoDesktopHalfError,
  DesktopPluginAlreadyExistsResult / DesktopInstallFailure / SourceMoved /
  DesktopInstallOKResult, PlanDesktopTreeAdmit (link / size; TESTONLY rel),
  DesktopRemoveLinked/NotInstalled/PairedHalf refuses + RemoveOK,
  AutoUpdateStateFixture / PlanSetAutoUpdate (managed refuse; no write).
  No clone / mkdir / publish / delete / config write.
- Evidence: `TestPlanCheckedDesktopFolderName`, `TestDesktopInstallRefuseTypography`,
  `TestDesktopTreeAdmitAndRemove`, `TestAutoUpdateStateAndPlanSet`.
- Next informal continues as **P16m** (not a formal PLAN stage).

### D274 — P16m: pack show/install CLI typography + toggle non-TTY (2026-12-06)
- Ported PackCLIUsageError, PackShowUnresolvedWarning / DryRunFooter /
  PlanPackShowTrailingLines, PackInstallNeedsTTYError / ConfirmPrompt / Aborted /
  PlanPackInstallAdmit, PackInstallSummaryLine / FailedRow / RestartHint /
  PlanPackInstallResultLines, PackExportError/Warning lines, ToggleNeedsTerminalMessage /
  PlanToggleAdmit, PluginToggleLabel / ProviderCategoryDefaultItem / NotFoundSuffix.
  No load_pack HTTPS / pack install / toggle write / TTY UI.
- Evidence: `TestPackShowTrailingLines`, `TestPlanPackInstallAdmit`,
  `TestPlanPackInstallResultAndExport`, `TestToggleAdmitAndLabels`.
- Next informal continues as **P16n** (not a formal PLAN stage).

### D275 — P16n: update-prepare refuses + git-pull autostash outcomes (2026-12-06)
- Ported UpdatePreparePinned/NoOwnedGit/Feed/LocalChanges/NameChanged/RenameCollision/
  ConcurrentChange refuses, CouldNotInspectPluginEditsError, UpdatedToCatalogPin/FeedCommit
  outputs, PlanUpdatePrepareEarlyRefuse, GitNotInstalled / PullFailed / TimedOut notes,
  LocalChanges Restored/Preserved/ReApplied/Conflicted notes, PlanGitPullPluginOutcome
  (no git / foreign / stash / pull / reapply branches). No pull / stash / clone / publish.
- Evidence: `TestUpdatePrepareRefuseTypography`, `TestPlanUpdatePrepareEarlyRefuse`,
  `TestPlanGitPullPluginOutcome`.
- Next informal continues as **P16o** (not a formal PLAN stage).

### D276 — P16o: deps-refresh refuses + autostash/publish decline typography (2026-12-06)
- Ported NodeDependenciesCouldNotBeRefreshedError, UpdateDeclaresNewPythonDepsRefuse /
  UpdateDeclinedError, PlanRefreshDeclaredDependencies (node/disabled/no-need/unattended/
  declined/would-consent; no install), AutostashCouldNotStashError,
  CouldNotDetermineInstalledGitRevisionError, Install/ReinstallDeclinedError,
  PlanPublishConsentRefuse. No npm/python install / stash / sync_venv / write.
- Evidence: `TestDepsRefreshRefuseTypography`, `TestPlanRefreshDeclaredDependencies`,
  `TestAutostashAndPublishConsentTypography`.
- Next informal continues as **P16p** (not a formal PLAN stage).

### D277 — P16p: capability consent typography + ScrubGitURL (2026-12-06)
- Ported CapabilityConsentHeader/Bullet/TrustNote/NonInteractiveRefuse/GrantPrompt/
  Granted/Declined lines + PlanCapabilityConsent (no grant write / no TTY),
  CapabilitiesListNone/Header/DeclaredNone + status marks/lines,
  ToolOverrideGrantPrompt/Granted/Denied + PlanToolOverrideGrant,
  ScrubGitURL / CanonicalSource / CouldNotSanitizeInstalledGitRemotePrefix
  (http(s) userinfo/query/fragment strip; tests use TESTONLY userinfo only).
- Evidence: `TestCapabilityConsentTypography`, `TestPlanCapabilityConsent`,
  `TestCapabilitiesListAndToolOverrideTypography`, `TestScrubGitURLAndCanonicalSource`.
- Next informal continues as **P16q** (not a formal PLAN stage).

### D278 — P16q: checkout-exact refuse typography + --ref SHA normalize (2026-12-06)
- Ported NormalizeExactRevision / RefMustBeFullCommitSHAError, GitCommitCouldNotBeFetchedPrefix /
  GitCheckoutOfCommitFailedPrefix / GitCommitVerbTimedOutError / CheckedOutRevisionMismatchError,
  CouldNotEnableSparseCheckoutPrefix, GitCloneTimedOutError / GitSubdirCheckoutTimedOutError,
  CouldNotReadPluginInstallMetadataError / PluginInstallMetadataMustBeJSONObjectError,
  PlanCheckoutExactVerify (HEAD≠resolved mismatch; no git). Reuses existing CloneFailureMessage.
- Evidence: `TestNormalizeExactRevision`, `TestCheckoutExactRefuseTypography`,
  `TestCloneFailureAndMetadataRefuse`, `TestPlanCheckoutExactVerify`.
- Next informal continues as **P16r** (not a formal PLAN stage).

### D279 — P16r: update_contract refuse typography + update CLI exit-70 (2026-12-06)
- Ported UpdateRefusal shaping for commit-build / image-marker(-invalid) / steward /
  Termux-source / detect-method refuses, RecommendedUpdateCommandForMethod,
  StewardUpdateMessage, RefusalReceiptDetail, PlanUpdateAdmission (fixture-only;
  no install-stamp read, no sealed-tree probe, no refusal receipt write, no apply).
- Automated `hermes update` / `--check` / `--plan` / `--yes` / `--force` stay exit 70.
- Evidence: `TestUpdateContractTypography`, `TestPlanUpdateAdmission`,
  `TestHermesUpdateMutatorsStayExit70`.
- Next informal continues as **P16s** (not a formal PLAN stage).

### D280 — P16s: subdirectory checkout refuse + metadata lock timeout + sparse pattern (2026-12-06)
- Ported GitSubdirCheckoutFailedPrefix, InstallMetadataLockTimeoutError / Seconds / lock
  basename, SparseCheckoutPattern + PlanRestrictCheckoutToSubdir (no mkdir / write),
  PlanClonePluginSubdirEarly git-missing admit (no PATH probe / no clone).
- Evidence: `TestSubdirCheckoutAndMetadataLockTypography`, `TestSparseCheckoutPatternAndPlan`,
  `TestPlanClonePluginSubdirEarly`.
- Next informal continues as **P16t** (not a formal PLAN stage).

### D281 — P16t: clone argv / autostash message + top-level mutator exit-70 (2026-12-06)
- Ported ClonePluginRepoArgs / PlanClonePluginRepoArgs (depth/blobless/no-checkout argv;
  no PATH probe / no clone), PluginUpdateAutostashMessage + AutostashPushArgs (no stash).
- Automated top-level `skills update|install|uninstall|trust`, `uninstall`, `proxy`, `doctor`
  stay exit 70.
- Evidence: `TestClonePluginRepoArgsAndAutostash`, `TestPlanClonePluginRepoArgs`,
  `TestTopLevelMutatorsStayExit70`.
- Next informal continues as **P16u** (not a formal PLAN stage).

### D282 — P16u: install post-enable refuse/prompt + setup/login/model/skills exit-70 (2026-12-06)
- Ported NoDepsSkippingConsentLine, PluginUnavailableError / CantInstallPluginError /
  PluginNotPublishedError / CouldNotPreparePluginDepsError, enable/memory-provider prompts,
  PlanInstallPostEnableGate (no TTY / no enable write / no deps install).
- Automated `setup` / `login` / `logout` / `model` / `skills check|audit|publish` stay exit 70.
- Evidence: `TestInstallPostRefuseTypography`, `TestPlanInstallPostEnableGate`,
  `TestSetupLoginModelSkillsCheckStayExit70`.
- Next informal continues as **P16v** (not a formal PLAN stage).

### D283 — P16v: install manifest/readable refuse + tools/profile/webhook exit-70 (2026-12-06)
- Ported CouldNotReadPluginManifestError / PluginManifestMustBeMappingError /
  PortablePluginManifestValidationFailedError / InstalledFileNotReadableError /
  InvalidLookingPluginWarning / PlanReadManifestForInstall (fixture-only; no disk read /
  chmod / install). Path args are TESTONLY display fixtures.
- Automated `tools` / `profile` / `webhook` / `sessions delete` / `gateway start` /
  `mcp add` stay exit 70.
- Evidence: `TestManifestInstallRefuseTypography`, `TestPlanReadManifestForInstall`,
  `TestToolsProfileWebhookSessionsGatewayStayExit70`.
- Next informal continues as **P16w** (not a formal PLAN stage).

### D284 — P16w: publish failure_class / recorded-install source + memory/skills exit-70 (2026-12-06)
- Ported PublishFailureClass, InstallCmdFailLine (Blocked/Error), RecordedInstallSource,
  PlanRecordedInstallAdmit (fixture-only; no publish / metrics / install).
- Automated `memory` / `skills browse|search|reset|list-modified` stay exit 70.
- Evidence: `TestPublishFailureClassAndInstallFailLine`, `TestRecordedInstallSourceAndPlan`,
  `TestMemoryAndSkillsBrowseSearchStayExit70`.
- Next informal continues as **P16x** (not a formal PLAN stage).

### D285 — P16x: scan-admit policy (pattern-id only) + skills inspect/mcp remove exit-70 (2026-12-06)
- Ported DangerousFindingsSummary / ShouldAllowPluginInstall / SecurityScanBlocked
  header+footer / reviewed-pin & user-accept reasons / PlanScanPluginTreeAdmit.
  Findings report body intentionally omitted; only pattern ids in dangerous summary.
- Automated `skills inspect|snapshot|tap|config|diff|repair-official` and `mcp remove`
  stay exit 70.
- Evidence: `TestDangerousFindingsSummaryAndShouldAllow`, `TestPlanScanPluginTreeAdmit`,
  `TestSkillsInspectSnapshotAndMCPRemoveStayExit70`.
- Next informal continues as **P16y** (not a formal PLAN stage).

## D286 — Direction change: full replacement, REMAINING.md as the work list (2026-12-06)
- Yuchen (via the coordinator, 2026-12-06 23:37 Asia/Tokyo) lifted the read-only / no-spawn /
  no-write / no-HTTP / exit-70 red lines. The goal is a full replacement of v0.23.6.
- Still in force: never touch the live Hermes, the real `~/.hermes`, or production machines; no
  force-push; services bind 127.0.0.1 by default; test credentials are `TESTONLY-…` fakes; no
  config fields that upstream does not have; CI stays in `ci/`.
- `docs/REMAINING.md` is generated by `scripts/gen_remaining.py` from the Go argparse tree and the
  upstream checkout. `TestRemainingListsEveryUnimplementedCLIPath` fails when an exit-70 path is
  missing from the list or a path with a handler is still listed unchecked.
- Work order follows the dependency groups in REMAINING (G0 infra → G1 local state → G2
  extensions → G3 network → G4 ACP/TUI-gateway → G5 TUI → G6 lifecycle).

## D287 — G1 sessions mutators: rename / pin / unpin / pinned / stats / delete (2026-12-06)
- Real writes to state.db, ported from `hermes_cli/sessions_cmd.py` and
  `persistence/sqlite/conversation/_store/{sessions,titles,retirement,local}.py`: lineage-wide
  pin (pinning unhides, except the hidden canonical Bot Chat); user-title CAS with sanitize,
  compression-ancestor transfer, ghost/retired Bot Chat release and conflict errors; delete with
  local-lineage scope, delegate cascade, branch orphaning, live turn-lease / compression-lock
  refusal, ledger refusals (`session_busy` / `unknown_execution`), retirement markers, route and
  local-receipt cleanup, unreferenced system prompts, and transcript files under `sessions/`.
- `ResolveID` now escapes LIKE wildcards and orders by `started_at DESC LIMIT 2`, as official
  `resolve_session_id` does (an id prefix with `_` no longer matches unrelated ids).
- Evidence: `TestSessionsMutatorsMatchOfficial` replays 28 cases recorded from official v0.23.6 by
  `scripts/oracle_sessions_mutators.py` (TESTONLY fixture `testdata/golden/sessions_mutators/`):
  stdout, exit code and a DB + `sessions/` snapshot per case.
- Not ported yet (noted in REMAINING): the `on_session_delete` plugin hook, retired-media /
  spillover collection, the live-gateway owner path, and full worker-receipt archival (the Go
  fence stores a reduced terminal worker record).

## D288 — G1 memory off / reset; G0 home bootstrap and save_config default stripping (2026-12-06)
- `hermes memory off` and `hermes memory reset [--target all|memory|user] [--yes]` port `hermes_cli/memory_setup.py` / `main.py`; 11 cases recorded from the official v0.23.6 CLI on throwaway TESTONLY homes (`scripts/oracle_home_cases.py`, `scripts/oracle_suites/memory.json` → `testdata/golden/oracle/memory.json`) replay in `TestMemoryOffResetMatchOfficial` (stdout, exit code, config.yaml, memories/ listing).
- `internal/home.EnsureSkeleton` ports `ensure_hermes_home` (subdirs `cron sessions logs logs/curator memories pairing hooks image_cache audio_cache skills`, 0700, SOUL.md seeded with official DEFAULT_SOUL_MD). Legacy-template SOUL.md in-place upgrade and HERMES_UID/GID ownership are not ported.
- `config.UpdateUserConfig` applies dotted edits like official `save_config`: an edit whose value equals the schema default is dropped unless the path was already explicit in the raw file; `_config_version` is stamped when absent.
- `scripts/oracle_home_cases.py` is the generic harness for later home-writing commands: one JSON suite per command family, golden replayed by `replayOracleHomeSuite`.

## D289 — G1 fallback list / remove / clear (2026-12-06)
- Ports `hermes_cli/fallback_cmd.py` and `fallback_config.get_fallback_chain`: chain from `fallback_providers` then legacy `fallback_model`, entries normalized (strip, base_url trailing `/` dropped), dedup by (normalize_provider, lowercased model, lowercased base_url). `clear`/`remove` persist via `config.UpdateUserConfig` (`fallback_providers` set, `fallback_model` popped; default `[]` stripped when it was not explicit).
- `provider.NormalizeProvider` embeds the official static `ALIASES` table (87 entries, dumped from v0.23.6). Provider-overlay profiles are not consulted (none exist in a fresh home).
- `fallback remove` on non-TTY stdin cancels exactly like official `curses_radiolist`; on a TTY Go shows the official numbered fallback instead of the curses menu (the curses menu belongs to G5).
- 15 cases recorded from the official CLI (`scripts/oracle_suites/fallback.json`; raw config.yaml text and file mode compared, so ruamel comment preservation and the create-time commented sections are covered) replay in `TestFallbackMatchOfficial`. Still open: `fallback add` (needs the `hermes model` picker) and `fallback check` (needs runtime provider resolution).

## D290 — save_config create-time commented sections; oracle harness compares raw text and mode (2026-12-06)
- `config.UpdateUserConfig` appends official `_SECURITY_COMMENT` / `_FALLBACK_COMMENT` (embedded verbatim from v0.23.6 in `internal/config/save_comments.json`) when it creates config.yaml, under the same conditions as `_commented_sections_for_save`.
- `scripts/oracle_home_cases.py` now records raw file text and permission bits for watched files; `replayOracleHomeSuite` compares both, so comment preservation and 0600 config writes are pinned by official output. memory/fallback goldens re-recorded.

## D291 — G0 config writer: full save_config, ruamel round-trip merge, YAML 1.1 scalars (2026-12-06)
- `config.SaveConfig` ports official `save_config` (file backend): ensure_hermes_home, canonicalize, keep `${VAR}` templates whose expansion is unchanged, `_strip_default_values` with `_explicit_config_paths` of the raw file plus `_config_version`, then `RoundTripMerge`, commented sections on create, 0600. `UpdateUserConfig` is now the official load_config → mutate → save_config round trip over `LoadForSave` (managed overlay not applied; save strips managed keys anyway).
- `config.RoundTripMerge` ports `utils.files.atomic_roundtrip_yaml_save`'s merge onto the existing text: key order kept, untouched nodes keep text/quotes/comments, changed scalars keep the inline comment at its column, new keys go after the mapping's last entry and its attached comments, absent keys are deleted with their trailing comments, sequences merge element-wise, non-empty flow collections stay flow, bool/null spellings are re-emitted canonically, `---` dropped, whitespace-only lines blanked, `_rt_value` double-quotes YAML 1.1-ambiguous words, None is written empty and floats as repr. 53 cases recorded from the official function (`scripts/oracle_rtwrite.py`, `scripts/rtwrite_cases.json`, incl. an edit of the full shipped `cli-config.yaml.example`) replay in `TestRoundTripMergeMatchesOfficial`. Two documented gaps are skipped: ruamel re-indents untouched 4-space blocks to 2, and re-emits a 1.1 octal `010` as `!!int '0o10'`.
- `pyval.FromYAML` now resolves plain scalars with YAML 1.1 rules like hermes_yaml (y/n/yes/no/on/off, `~`, 0b/0x/0-octal/sexagesimal ints, dotless-mantissa floats); yaml.v3 alone read `enabled: off` as a string. Pinned by `TestYAML11PlainScalarsMatchOfficial` (values from the official loader).
- `pyval.YAMLDump` nested sequences now use ruamel's `-   - x` layout (sequence=4, offset=2).

## D292 — G1 moa list / delete (2026-12-06)
- Ports `hermes_cli/moa_cmd.py` list/delete and `moa_config.normalize_moa_config` (`internal/config/moa_normalize.go`: preset normalization, slot cleaning, reasoning-effort parsing, number/bool/fanout/privacy coercions with Python `float()`/`int()` semantics). `delete` writes `cfg["moa"] = normalize_moa_config(moa)` through `config.SaveConfig`, so the flattened default-preset view lands in config.yaml exactly as official.
- Official quirk kept: argparse accepts the `rm` alias but `cmd_moa` has no handler for it, so `hermes moa rm X` exits 1 with `Unknown moa subcommand: rm`.
- 13 official-recorded cases (`scripts/oracle_suites/moa.json`) replay in `TestMoaMatchOfficial`, raw config text included. `moa configure` stays open (needs the provider inventory model picker).
- RoundTripMerge fix: insertions at one offset keep nested-before-parent order (pinned by the `nested_and_root_append_at_eof` writer case).

## D293 — G1 skin list/use/set; config set/unset through the round-trip writer (2026-12-06)
- Ports `hermes_cli/skin_engine.py` built-in skins (9, embedded from the official `_BUILTIN_SKINS`; `internal/skins`) and the `skin` command: `list`, `use`/`set` write `display.skin` via the config set path; unknown skin falls back to default with the official stderr notice. 10 official-recorded cases replay in `TestSkinMatchOfficial`.
- `config set`/`config unset` now write like official `write_config_keys`: round-trip document merge (`RoundTripMerge`, `_rt_value` double quotes so `off` lands as `"off"`, inline comments kept) and `drop_other_access` (mode minus other bits; new file 0640). 8 official-recorded cases in `TestConfigSetUnsetWritesMatchOfficial` (raw text + mode).
- `pyval.Str` of a list/dict is now its repr (`['web', 'terminal']`), matching Python `str()`; the set confirmation line uses it.

## D294 — G0 toolset resolution; G1 tools list/enable/disable, memory status; ruamel re-indent (2026-12-07)
- `internal/toolsets` ports `tools/toolsets.py` `_get_platform_tools` (explicit vs composite branches, default-off set, platform restrictions, native-toolset recovery, plugin toolsets with `known_plugin_toolsets`, context engine, MCP merge with `mcp-<server>` aliases and `no_mcp`, legacy `hermes` alias and `toolsets: [kanban]` fallback, `agent.disabled_toolsets` tool-level pruning incl. bundle/posture non-core deltas and legacy `*_tools` names), `_save_platform_tools` (preserved MCP entries, `known_*_toolsets`, disabled-list reconciliation) and `toolsets_partially_stripped`. Static tables plus the registry view a fresh CLI sees are dumped from v0.23.6 by `scripts/dump_toolsets.py` into `internal/toolsets/data.json` (re-run on a rebase).
- Plugin view: Go cannot run Python plugin `register()`, so the registry view is the bundled one (the a2a plugin toolset and the 11 bundled plugin platforms), switched off when `plugins.disabled` names `a2a-platform` / `platforms/a2a`. User-installed Python plugin toolsets are not visible until G2 plugin execution lands. The xAI OAuth auth-store probe for `x_search` is not ported (env / `.env` `XAI_API_KEY` is).
- `hermes tools list|enable|disable [--platform]` (`tools_config_mcp.tools_disable_enable_command`) and `hermes memory status` (`memory_setup.cmd_status`; installed Python memory-provider plugins are not loaded, a configured provider prints the official not-installed copy with the catalog install hint). 30 + 7 official-recorded cases: `TestToolsListEnableDisableMatchOfficial`, `TestMemoryStatusMatchOfficial`.
- Writer gaps closed (`config/rtreindent.go`, run after `RoundTripMerge`): ruamel re-emits the whole document, so block keys and dashes move to the 2/4/2 layout (zero-indented `- x` lists and 4-space maps are re-indented), dash gaps become one space (three before a nested sequence), block-scalar bodies sit two columns past the key, inline comments keep their absolute column (min one space, also after a grown flow collection), multi-line flow collections and plain scalars are joined onto one line, and untouched numbers are re-emitted like ruamel (`+` dropped, sexagesimal → decimal, 1.1 octal → `!!int '0o…'`, negative hex/binary → `!!int '0x-…'`, float underscores → leading zeros, `.NaN`/`.Inf` lowercased). 19 new official cases in `TestRoundTripMergeMatchesOfficial`; the D291 `indented_4` and `int_formats_unchanged` skips are gone.
- Still a writer gap: YAML 1.1 non-string mapping keys (`y`, `n`, `on`, `off`, `null` load as bool/None officially and come back as `true:` / quoted strings); `pyval.Map` keys are strings. Two cases stay skipped.
- `scripts/regen_remaining.sh` regenerates REMAINING.md in one step.

## D295 — G1 bundles; Rich text/table renderer; safe_dump line folding (2026-12-07)
- `internal/rich` ports the slice of Rich the CLI prints through: markup tags (`[bold]…[/]`, escapes), cell widths (table dumped from Rich into `rich/cells.json` by `scripts/dump_rich_cells.py`), `Console.print` wrapping (`divide_line`, wrapped lines keep their trailing space), width = `COLUMNS` else 80 when stdout is not a TTY, and `Table` with the HEAVY_HEAD box: `_collapse_widths`/`ratio_reduce` with round-half-even, centered title, bold header, per-column justify, cell overflow `ellipsis` (long words keep their own line and end in `…`). Colour/styles are not emitted (the oracle runs NO_COLOR, TERM=dumb); `:emoji:` codes are not replaced.
- `hermes bundles list|show|create|delete|reload` (`hermes_cli/bundles.py` + `agent/skill_bundles.py`): `<HERMES_HOME>/skill-bundles/*.yaml|*.yml` (`HERMES_BUNDLES_DIR` override), slug = `slugify_skill_name`, first file wins on duplicate slugs, broken/empty files skipped, default description, create via `--skill` or `skill>` stdin lines, `--force`, atomic write keeping an existing mode (new 0644). A fresh process always reports `No changes. N bundle(s) loaded.` on reload, like official. 7 official-recorded cases at COLUMNS 30/40/60/100 in `TestBundlesMatchOfficial`.
- `pyval.YAMLDump` now folds long plain and single-quoted scalars at width 80 like ruamel `write_plain`/`write_single_quoted` (break before a word that would pass 80, so the wrapped line keeps its trailing space). Double-quoted folding is not ported.
- Oracle harness: steps may set `env` (both recorder and Go replay); replay sets COLUMNS=100 and uses a `/tmp/tmpXXXXXXXX` home so printed paths wrap at the same column as the recording.

## D296 — G1 sessions prune/archive (2026-12-07)
- `internal/store/prune.go` ports the shared prune/archive selector (`_prune_filter_where`/`_prune_where`: the 22 filters, ended-only guard, tri-state archived, pinned spared incl. unpinned continuations of a pinned segment, `lineage_tips_only` + Bot Chat exemption for archive, whole compression lineages for prune via the continued-ancestors CTE), `list_prune_candidates`, `count_prune_matches(pinned_only)`, `count_open_prune_matches`, `prune_sessions(exclude_active_write_guards)` with `retire_prunable` (local conversations swept only whole, live-ledger rows skipped, sweep markers with `expires` except derived Bot Chat/A2A/bot_room/api ids) and `prune_retired_tombstones`, `archive_sessions`, and `prune --never-active` (`never_active_keyed_sessions` / `prune_never_active` with routing-entry count).
- CLI (`hermes_cli/sessions_cmd.py` `_cmd_prune_or_archive`, `session_filters.py`): bare prune = `--older-than 90`; durations, bare days and `fromisoformat` shapes (naive = local); empty-window errors; describe text; pinned/open notes; 15-row preview + `… N more`; confirm with EOF/decline exit codes; `Pruned N` / `Archived N`; transcript files removed.
- The delete fence now also writes the terminal identity pointer (`gateway.terminal_identity.v1.<sha256>`) for retired admissions, as official `retire_terminal_receipts` does.
- Not ported: the always-on gateway owner path (`live_owner()` → `owner_prune` RPC) and the `held_refusal` holder scan before a local prune (`--force` is accepted and does nothing); `retire_spillover`/retired-media collection and the `on_session_delete` plugin hook (no Python plugins). 29 official-recorded cases (stdout, exit, DB rows, state_meta keys, routing, transcript files) in `TestSessionsPruneArchiveMatchOfficial`.

## D297 — G1 cron runs/history, incidents, notepad (2026-12-07)
- `internal/cron/ledger.go` opens the official profile-local SQLite files under `<HERMES_HOME>/cron`: `executions.db` (executions ledger with the migrated column order incl. `delivery_outcome`/`scheduled_instant`/`progress_at` and indexes; `cron_incidents` lives in the same file) and `notepad.db` (`cron_notepad`), WAL, busy timeout 30 s / 5 s, `synchronous=FULL` on the ledger, like `open_db`.
- `hermes cron runs|history [job_id] [--limit]` (newest instant first, limit clamped 1–500), `hermes cron incidents [--state] [list|ack <id>]` (banner, whitespace-collapsed 160-char error, closed is terminal), `hermes cron notepad <job_id> [list|get|set|delete]` (16 KB value / 128-char key / 64 KB per-job caps, `hermes_time.now().isoformat()` stamps). `cron remove` now clears the job's notepad like `remove_job`.
- Oracle harness: cases may seed SQLite (`sql`), scrub volatile stdout (`scrub` regexes → `<SCRUB>`), and watch query results (`sql:<file>|<query>`). 5 official-recorded cases / 32 steps in `TestCronLedgerMatchOfficial`.

## D298 — G1 checkpoints status/list/clear/clear-legacy (2026-12-07)
- `hermes checkpoints [status|list] [--limit]`, `clear [-f]`, `clear-legacy [-f]` port `hermes_cli/checkpoints.py` over `maintenance.store_status` / `clear_all` / `clear_legacy`: `<HERMES_HOME>/checkpoints` with the v2 shared `store/` (project metadata `store/projects/<hash>.json`, commit counts via `git rev-list --count refs/hermes/<hash>` with the official config isolation env), `legacy-*` archives, `format_bytes`, ages, the `[y/N]` confirm (EOF/decline → `Aborted.`, exit 1) and the non-blocking `store_lock` file `<HERMES_HOME>/.checkpoints.lock` (0600, kept after a clear).
- `checkpoints prune` stays unported (orphan detection with parent-identity checks plus the git `Pruner` reclaim/size cap); it is the next checkpoints item.
- Oracle harness: cases may run `setup` shell lines in HERMES_HOME (used here to build a real bare git store). 5 official-recorded cases in `TestCheckpointsMatchOfficial`.

## D299 — REMAINING counts: one unit per checkbox, generated and test-checked (2026-12-07)
- The previous header counted only CLI leaves (319 exit-70 of 354 listed), while G0 infrastructure, partial flags, ACP/TUI methods and slash commands were prose bullets or one bullet holding many names, so summing "items" gave other numbers (the 378 reported last round mixed those units).
- `scripts/gen_remaining.py` now emits every unit as its own checkbox line (CLI leaf, partial flag, ACP method, TUI gateway method, slash command, undispatched tool, infrastructure item), each `###` section carries `(open left of total)` computed from its lines, and the header table sums open/done/total per `##` group plus the overall total. The CLI-only exit-70 count stays as a separate line.
- `TestRemainingCountsConsistent` re-parses REMAINING.md and fails when a section tally, a group row, the total, or the CLI exit-70 count (header vs unchecked `hermes …` lines vs live argparse inventory) disagree.

## D300 — G1 checkpoints prune (2026-12-07)
- `hermes checkpoints prune [--retention-days N] [--max-size-mb N] [--keep-orphans] [-f]` ports `cmd_prune` + `maintenance.prune_checkpoints` + `pruning.Pruner` (`internal/cli/checkpoints_prune.go`): preview of `store_status` orphans (v2 projects and pre-v2 shadow repos, `exists` = path exists) with the `[y/N]` confirm, and the confirmed identities bound as the orphan allowlist (empty preview → empty allowlist; `--force` → none). Under the non-blocking store lock: aged `legacy-*` archives (dir mtime), pre-v2 repos (orphan when the marker is missing or the workdir is observably gone without parent identity; stale by newest mtime), then v2 projects (`_workdir_is_observably_gone` with recorded `workdir_parent_dev/ino`, empty parent only counts when it is a mount point; stale by `last_touch`), `update-ref -d` + index/metadata removal, `reclaim` (reflog expire + `gc --prune=now`, `refs/heads`/`branches` restored, `.gc-pending` cleared) when anything was deleted or a gc is pending, then `enforce_size` (round-robin drop of each ref's oldest snapshot via `commit-tree` with the original dates, `update-ref` CAS, gc per rewrite, 20 rounds, error when still over the cap). Bytes reclaimed = max(sum, size delta).
- `gitlock.clear_stale_tmp_packs` (10-minute floor, skipped while any `git`/`git-*` process runs; Linux `/proc` scan stands in for psutil and fails closed).
- `_run_git` port shared with status (`HERMES_CHECKPOINT_TIMEOUT` clamped 10–60 s, gc ×3, process-group kill on timeout). Project metadata and pre-v2 scans now use directory order like `iterdir`/`glob`, and `projects/.x.json` counts (pathlib glob matches dotfiles).
- 6 official-recorded cases / 17 steps (`scripts/oracle_suites/checkpoints_prune.json`, real bare stores with deterministic commits, packed-refs and directory snapshots) in `TestCheckpointsPruneMatchOfficial`; busy lock, allowlist binding, `--keep-orphans` no-prompt (ported from `test_checkpoints_prune.py`) and tmp-pack sweep are Go unit tests.

## D301 — REMAINING also counts bare group commands that still exit 70 (2026-12-07)
- argparse groups with an optional subcommand run their own default when called bare (`hermes profile` → status, `hermes gateway` → foreground run, `hermes skills` …). Go dispatched those to `notImplemented` (exit 70) but the inventory only walked leaves, so 42 exit-70 paths were missing from REMAINING. `cliInventory` now emits the bare path of every such group; the CLI exit-70 count goes from 318 to 360.

## D302 — G1 profiles batch 1: bare `profile`, `profile list|show|use` (2026-12-07)
- `internal/cli/profile_cmd.go` ports `profile_cmd._profile_status/_profile_list/_profile_show/_profile_use` over `profiles.list_profiles`: default home plus live named profiles (`PROFILE_ID_RE`, identity markers, tombstones under `profiles/.deleted/`), model/provider from each profile's own config.yaml (`model` string or `default`/`model` + `provider`), `distribution.yaml` name/version/source, `profile.yaml` `display_name` and `format_profile_label`, SKILL.md count via `iter_skill_index_files`, gateway liveness from each home's `gateway.pid`, `build_alias_map` over `~/.local/bin` (head-only reads, binaries skipped, suffixed files ignored, custom alias wins), unfinished deletes with `delete_incomplete_message`, and the shared-credential warnings (`shared_channel_credentials`: dotenv credential keys + `platforms.<id>.token|api_key` in both nestings). `credential_env_keys()` and the non-exclusive platform set are dumped from v0.23.6 by `scripts/dump_profile_channels.py` into `internal/cli/data/profile_channels.json`.
- `profile use` writes `<root>/active_profile` atomically via `active_profile.tmp` (`default` removes it), with the official invalid / reserved / missing / delete-incomplete errors; the echo keeps the typed spelling.
- Startup side effects reproduced where they change output: these commands run `ensure_hermes_home` for the active home first (official startup does it for every command, so `SOUL.md: exists` on a fresh home), and a profile that shares a bot credential with default gets `ensure_hermes_home` too (official `non_exclusive_platforms` discovers plugins under that profile's scope). Not reproduced: the extra `backups`/`cache`/`installs` dirs other startup code creates, and the multiplexer-served gateway check (needs the G3 gateway).
- 2 official-recorded cases / 20 steps in `TestProfileReadMatchOfficial` (`scripts/oracle_suites/profile_read.json`).

## D303 — G1 profiles batch 2: `profile alias`, `profile info` (2026-12-07)
- `profile alias <name> [--name ALIAS] [--remove]` ports `_profile_alias` + `check_alias_collision` / `create_wrapper_script` / `remove_wrapper_script`: alias-name validation, reserved names, hermes subcommands and memory-provider commands (tables dumped from v0.23.6 into `internal/cli/data/profile_channels.json`), `which`-style PATH lookup (our own wrapper may be overwritten), `~/.local/bin/<alias>` = `#!/bin/sh\nexec <shlex.quote(which hermes) or hermes> -p <profile> "$@"` with the exec bits added, the not-in-PATH warning, and the remove paths (only our wrappers are removed; orphan alias cleanup without a profile; the official error/notice texts).
- `profile info <name>` ports `describe_distribution` → `DistributionManifest.from_dict` validation (mapping, `name`, `env_requires` list of mappings with names, `distribution_owned` list) and the `_INFO_FIELDS` / environment-variable rendering; a missing profile uses `_existing_profile_dir` (directory only, not liveness).
- Memory-provider names come from the dumped table (empty for a stock install); user-installed memory provider plugins are not scanned yet (G2 plugins).
- 1 official-recorded case / 24 steps in `TestProfileInfoAliasMatchOfficial` (wrapper text and mode watched).

## D304 — `fallback add|check` and `moa configure` wait for the G0 provider/model picker and runtime resolution (2026-12-07)
- `fallback add` is official `cmd_fallback_add`: `_require_tty`, snapshot `model` + the auth store's active provider, run `select_provider_and_model` (the full `hermes model` picker: provider list, OAuth/API-key prompts, live `/models` fetch, curses menus), read the picked `model` back, restore the primary route, then append. Without the picker there is nothing real to port; a stub would be refusal text again.
- `fallback check` is `fallback_check.check_entry_static/live`: each entry goes through `resolve_runtime_provider` + `runtime_readiness` (credential pool, OAuth stores for anthropic/nous/codex/qwen/xai, custom endpoints, `moa` virtual provider), and `--live` sends one request per entry. Recorded sample (`tmp/fbcheck_out.json`, 3 cases): a mixed chain prints `ready (static)` for openrouter/custom/openai/moa/deepseek, `auth` with the official hint for anthropic and nous, `config` for an unknown provider, exits 1, and `--json` carries `checked_at` (volatile, needs a scrub). Both depend on the same G0 runtime provider resolver that `hermes model`, `auth`, and the agent loop's non-chat api_modes need.
- `moa configure` uses `_pick_slot` over `_model_options()` (the picker's provider/model catalogue) and `curses_radiolist`; non-TTY it falls back to the numbered prompt fed by the same catalogue.
- Order: G0 runtime provider resolution (`resolve_runtime_provider`, readiness, credential pool) → `fallback check` (static, then `--live` against a loopback mock) → G0 `select_provider_and_model` (numbered non-TTY path first, curses in G5) → `hermes model`, `fallback add`, `moa configure`. The recorded sample stays the acceptance case for `fallback check`.

## D305 — "official deleted coder/.env when only coder/.env existed": not reproducible, no such code path (2026-12-07)
- Last round's note: with a profile `.env` but no default `.env`, the official CLI seemed to remove `profiles/coder/.env`.
- Probed the official v0.23.6 CLI on throwaway homes (only `profiles/coder/{config.yaml,.env}`; `.env` holding a Telegram/Discord bot token, an API key, or empty; with and without a default `config.yaml` that has a platform token) under `profile`, `profile list|show|use|info|alias|describe|export`, `profile create` (plain, `--clone`, `--clone-from coder`), `-p coder profile|config show|status|memory status|tools list|sessions list`, `status`, `config show`, `tools list`: 26 runs, the file survived every time with the same bytes.
- Source search: the only code that unlinks a profile's `.env` is `delete_profile` (whole tree), `_materialize_symlinked_files` (replaces a symlinked `.env` in a fresh clone), `prepare_imported_tree` (swaps a symlinked `.env` in an import staging dir), and `env_loader` sanitising (atomic rewrite, never a delete). `backfill_profile_envs` only seeds a missing `.env`. None of these fires on a read command.
- Most likely cause of the observation: the oracle harness watched only `profiles` (directory names), so a missing `.env` in a step's snapshot could not have been seen; the note probably came from a harness case that never wrote that file. No code change. If it recurs, record it as a case that watches `profiles/<name>/.env` and fix it then.

## D306 — G1 profiles batch 3: `profile describe`, `profile rename`, `profile migrate-identity`, `profile purge-identity` (2026-12-07)
- `describe` ports `_profile_describe`: flag validation (stderr, exit 2), show (`[auto] ` tag, `(no description set …)`), `--text` through `write_profile_meta` (safe_dump in insertion order, `description_auto: false`, atomic write keeping the mode). `default` maps to the current HERMES_HOME. `--auto` (the auxiliary-LLM describer) is a partial flag in REMAINING; it needs the G0 auxiliary client.
- `rename` ports `rename_profile`: `default` sets a 64-char-capped `display_name`, reserved/invalid/exists/unknown errors, user and system systemd unit removal when the unit pins this home (`owned_by_profile`, `↷ … left alone` otherwise), gateway stop through `gateway.pid` with the cross-home refusal, tombstone handling for a live multiplexer and for an unfinished delete (renaming it clears the tombstone), `previous_names` history, wrapper move, active-profile retarget, then identity migration.
- Identity rekey/purge ports `persistence/sqlite/housekeeping/profile_identity.py` over the root and profile `state.db`: routing-collision refusal, `sessions.profile_name|session_key|origin_json`, heartbeats, delivery obligations, telegram topic tables (only when the lazily added columns exist), `gateway_routing` entries, API-binding and local-policy receipts in `state_meta`; the purge deletes routing/heartbeats/topic rows and marks pending delivery obligations `abandoned`. Checkpoint projects under the profile home are rekeyed (`manager_profile_rename`: new ref when absent, ancestor check, metadata with volume evidence, ledger rebase, old ref/metadata/ledger/index dropped).
- Live multiplexer (live default gateway with `served_profiles` in `gateway_state.json`): official asks the gateway's control socket. Go has no control-socket client yet, so it prints the official failure with reason `no response from gateway control socket` and the retry command. Wired for real when the G3 gateway lands.
- Not ported: memory-provider `on_profile_renamed` hooks (G2 plugins), s6 registration (container-only), Bot Desktop stop (no Go Bot Desktop exists to stop).
- Evidence: `TestProfileDescribeRenameIdentityMatchOfficial` (3 official cases, 41 steps, stdout + stderr + profile.yaml + wrappers + 4 state.db queries), `TestProfileRenameRekeysCheckpointProjects` (real git store; same output and metadata as an official probe), `TestProfileRenameRemovesOwnedUserUnit`.

## D307 — G1 `profile delete` (2026-12-07)
- Ports `delete_profile`: default/unknown/invalid errors, the summary (model/provider, skills, distribution, alias, running gateway), `Type '<name>' to confirm:` (EOF → newline + `Cancelled.`), service cleanup, gateway stop, backend stop (`_profile_bound_backend_pids` over `/proc`: same user, hermes argv, a `serve|dashboard|gateway` token, bound by `-p/--profile` or `HERMES_HOME`, never this process or its ancestors; SIGTERM then SIGKILL after 10 s), `incomplete` tombstone, active-profile reset, identity purge, wrapper removal, the `gateway.lock` owner wait (flock probe, 60 s), rmtree with +w on read-only dirs and 3 attempts, `deleted` tombstone rewrite (never created), and the pending-settlement error.
- Evidence: `TestProfileDeleteMatchOfficial` (12 steps incl. a 0555 subdir, a stale `gateway.pid` for another home, an unfinished delete, state.db purge), `TestProfileDeleteStopsBoundBackends` (spawns real processes).

## D308 — Oracle harness: fixture copies, opt-in stderr, fresh HERMES_HOME per step (2026-12-07)
- `scripts/oracle_home_cases.py` cases may `copy` repo fixtures into the home (here the official-created `sessions_mutators/fixture.db`, then `sql` edits) and set `"stderr": true` to record and compare stderr.
- `replayOracleHomeSuite` resets `HERMES_HOME` before each step: each official step is a new process, while Go's in-process `-p`/active-profile override used to leak into the next step.
- `checkpoints_prune` setup now writes the store's `user.name`/`user.email` like official `_init_store`; rewritten snapshot commits no longer depend on the host's fallback identity or on `GIT_*` variables in the caller's shell. Golden re-recorded.

## D309 — G1 `profile export` / `profile import` (2026-12-07)
- Ports `export_profile` / `import_profile` and their helpers: the managed export dir (`profile-exports/<name>-<YYYYmmdd-HHMMSS>.tar.gz`, a Git-checkout fallback chain, refusal of a symlinked or foreign-owned dir); the copytree ignore (non-exportable entries, `_EXPORT_CREDENTIAL_FILES` at any depth, `PROFILE_CREDENTIAL_PATHS` plus root store copies for named profiles, PM runtime roots, the default profile's root allow-list plus npm lockfiles); `scrub_export_secrets` (secret-envelope masking re-dumped with `json.dumps(indent=2)`, links materialised only when content changes); `make_targz` (GNU format, sorted recursion, absolute links into the profile rewritten relative); `archive_root_dirs`, `normalize_archive_parts`, `safe_extract_targz(allow_symlinks=True)` (links last, no link through a link, a final containment check on a renamed root, hardlinks and devices refused); `prepare_imported_tree` (PM runtime roots removed, `config.yaml` world bits dropped, `.env` materialised and set to 0600); publishing via rename; the tombstone clear; the wrapper script.
- Constant tables come from official v0.23.6 via `scripts/dump_profile_tables.py` → `internal/cli/data/profile_tables.json`.
- `os.path.realpath` is non-strict, so missing link targets resolve lexically. `pyRealpath` reproduces that; `EvalSymlinks` would have accepted an escaping `../../etc` link.
- Startup now applies `_secure_file` to a freshly seeded `SOUL.md` (0600 unless managed or in a container, `home.ChmodSkipped`), as official `_ensure_default_soul_md` does. A default-profile export showed the gap.
- Known gap: `RedactSensitiveTextForce` is still the P5 subset (prefix tokens, Bearer, PEM, JWT). The official force pipeline (`agent/redact.py` plus 15 helper modules: ENV/YAML/JSON assignments, CLI flags, connection strings, URL credentials, …) is not ported. `scripts/oracle_suites/profile_archive_redact.json` records the official output for assignment-shaped secrets. Its replay test lands with that port, tracked as partial `profile export (full force-redaction pipeline)`.
- Harness: `tar:<glob>` watches (member name/type/mode/linkname/content, sha256 for binary), `tree:<rel>` watches (recursive kind/mode/content|link), and `<TMP>` substitution in argv/setup/stdout so paths outside the home can be checked.
- Evidence: `TestProfileExportImportMatchOfficial` (6 cases, 30 steps: a round trip with links/binary/envelopes/credential exclusion, an outside link refused on import, the default allow-list, managed paths, errors, and 14 malformed or edge-case archives).

## D310 — `pyval.YAMLDump`: ruamel double-quoted folding and quote-style choice (2026-12-07)
- Ports ruamel `Emitter.write_double_quoted` (allow_unicode, best_width 80): `ESCAPE_REPLACEMENTS` (`\a \b \v \f \e \N \_ \L \P`), `\xXX`/`\uXXXX`/`\UXXXXXXXX` for non-printables, and the fold before a space or after an escape. The fold has the backslash continuation rule: none when the next word holds no quotes and the next line does not start with a space. Escapes now follow ruamel's printable ranges, where Go's `unicode.IsPrint` treated U+00A0 as non-printable.
- Ports the style choice from `analyze_scalar` + `choose_scalar_style`. Special characters, `space_break` and `break_space` force double quotes. A quoted scalar holding `'` or `\n` is double-quoted. Bare Unicode line breaks (`\x85`, `\u2028`, `\u2029`) stay single-quoted and are written as the break char plus the indent (`write_line_break(br)` + `write_indent`).
- Evidence: `TestYAMLDoubleQuotedMatchesOfficial`, 1,800 strings (600 random mixes × map/nested/sequence) recorded from official `hermes_yaml.safe_dump` by `scripts/gen_yaml_dq_corpus.py`, 1,800/1,800 identical.
- The remaining YAML writer gap is still D294's YAML 1.1 non-string mapping keys.

## D311 — `profile create`: official cases recorded, port planned (2026-12-07)
- `scripts/oracle_suites/profile_create.json` → `testdata/golden/oracle/profile_create.json` (6 cases: fresh defaults, `--no-skills --no-alias --description`, `--isolated-auth` / `--no-credentials`, `--clone`, `--clone-all`, 8 refusals). There is no replay test yet; the handler still exits 70.
- What the port needs, in order:
  1. The bundled skills tree plus `tools/skills_sync.sync_skills` (`.bundled_manifest` `name:md5`; 44 skills on a fresh profile, essentials only with `.no-bundled-skills`). The Go binary has to carry the official `skills/` tree (3.9 MB) the way the Python install does.
  2. `create_profile`: staging + publish, `_bootstrap_profile_dir`, `finish_profile_layout`, `_clone_all_into` with its exclude tables (already dumped in `profile_tables.json`), and `strip_channel_settings`.
  3. `mirror_launch_credentials`: `.env` copy over the placeholder stub with channel keys stripped, the `auth.json` share/copy, the single-use OAuth grant strip, and voice sections.
  4. `inherit_launch_model`: `normalize_main_model_assignment` and endpoint seeds. This step also writes `config.yaml` through `save_config` and runs `ensure_hermes_home` for the new profile (`backups/`, `.env.lock`, …).
  5. The receipt printout.
- `default_plugins.ensure_defaults` (catalog fetch + installs) belongs to the G2 plugin manager. Until then a Go create records it as an explicit warning, never a silent skip.
