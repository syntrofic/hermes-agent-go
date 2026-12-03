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
