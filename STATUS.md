# STATUS

Upstream baseline: Hermes Agent v0.23.6 (`a6d60eda2aa6d0bf59189a79647ca8e35600a141`). License MIT.

## Phase progress
| Phase | State |
|---|---|
| P0 inventory, goldens, PARITY/PLAN, skeleton | done |
| P1 CLI shell (argparse + command tree) | **done** (see results below); remaining P1 residue listed in PARITY.md §A |
| P2 home/config | **P2c done** (check/migrate, edit seed, route-guard, secret refs, managed overlay, moa presets). Remaining P2 residue in PARITY.md |
| P3 state.db | **P3b done** for list/export jsonl, insights empty states, basic logs tail, lazy tables, and column reconcile. Remaining: export md/html/trace, browse, non-empty insights, logs filters, full schema-version data-migration ladder, lazy-table SQL goldens |
| P4–P11 | not started |

## Inventory summary (upstream v0.23.6)
- Python prod ≈1.2M lines / 3,712 files; TS/TSX ≈1.26M lines; tests ≈1.93M lines.
- 446 argparse parsers (71 top-level commands, 444 `--help` pages), 90 slash commands, 60 tools / 49 toolsets,
  ~110 top-level config keys, 331 secret env vars, ~40 SQLite tables, 20 gateway platform plugins, 37 model providers.

## Plan summary
P1 CLI shell → P2 home/config → P3 state.db → P4 agent core + OpenAI-compatible provider → P5 core tools → P6 REPL & slash commands
→ P7 skills/memory/MCP → P8 cron + gateway → P9 other model APIs/OAuth → P10 serve/ACP/dashboard compat → P11 plugins & long tail.
See PLAN.md.

## Parity results
(see PARITY.md; each check box is only ticked with an automated test)

P1 results (oracle = upstream v0.23.6 run locally, Python 3.14):
- `--help` of all 444 parser pages: **444/444 byte-identical** at COLUMNS=100, 80 and 60 (`go test ./internal/cli -run TestHelpGolden`).
- Argument parsing (8,714 generated argv cases: unknown flags, abbreviations, `--opt=val`, choices/type errors, required, mutex, exit codes, stderr/stdout text, parsed namespace): **8,714/8,714 identical** (`TestParseGolden`; differential script `scripts/argparse_diff.py`).
- `hermes completion bash|zsh|fish`: byte-identical.
- P2a: `hermes config get` replays 3,666 recorded rows (every DEFAULT_CONFIG key path + seed config × plain/json/raw) byte-identical.
- P2b: 16 CLI goldens (`testdata/golden/p2_cli.jsonl`) for set/unset/get-env/usage/expand/section-guard/moved-command/memory-plugin hints, plus `config show` (Install line normalized) and `-p/--profile` (path/invalid/missing/sticky). `.env` parser/writer unit tests. `--version` extra lines covered with documented Go differences.
- P2c: `config check` 4/4 goldens (seed / missing file / stamped-current / `.env` key; 340-line listings). `config migrate` 2/2 non-TTY goldens (unversioned seed stamps `_config_version: 56` and offers 12 new optional keys, EOF declines; already-current still lists 223 optionals). Route-guard unverified-host notice + kept `base_url`. `model.api_key` secret-ref (`.env` 0600 + `${HERMES_MODEL_API_KEY}` in yaml). `config edit` creates the embedded `cli-config.yaml.example`, prefers `EDITOR` over `VISUAL`. MoA user `presets` map is authoritative. Managed overlay (`HERMES_MANAGED_DIR`) wins at get-time and refuses set of pinned keys. Tests: `TestConfigCheckGolden`, `TestConfigMigrateGolden`, `TestConfigSetRouteGuardGolden`, `TestConfigSetSecretRefGolden`, `TestConfigEditCreatesExample`, `TestMoaPresetsAuthoritative`, `TestManagedOverlay`.
- Still exit 70: all non-config commands except completion/help/version (and the P2 config commands now implemented).
- P3a: `internal/store` opens `state.db` with `modernc.org/sqlite` and the official v0.23.6 apply DDL (SCHEMA_VERSION 34). A fresh Go DB’s `sqlite_master` matches an official first-run dump: **78/78 objects**, **0 SQL mismatches** (FTS shadow-table SQL ignored as engine-internal). Sessions/messages insert/get/list and FTS MATCH work; Open is idempotent (`TestSchemaMatchesOfficialMaster`, `TestSessionMessageCRUD`, `TestOpenIsIdempotent`).
- P3b: `hermes sessions list` **9/9** goldens (default / bare / `--all` / `--source cli` / `--source cron` / `--limit 1` / `--workspace` / workspace miss / no-db, and no-db does not create `state.db`). `hermes sessions export` jsonl **4/4** (single `sess-alpha`, all 7 lines including hidden, missing id exit 1, no-db). `hermes insights` empty-state **2/2** (no store vs none in last 30 days). `hermes logs` missing-file (exit 1, two-line error) and basic tail header. Lazy tables: `EnsureLazyTables` creates `hosted_rooms*` + `delivery_obligations`; default `Open` stays at 78 objects (`TestEnsureLazyTables`, `TestOpenDoesNotCreateLazyTables`). Historical column reconcile: a 3-column `sessions` table gets official columns on `Open` and keeps rows (`TestReconcileAddsMissingColumns`). Fixture: `testdata/store/sessions_fixture.db`. Goldens captured with `TZ=UTC LANG=C.UTF-8 TERM=dumb NO_COLOR=1`. Tests: `TestSessionsListGolden`, `TestSessionsListNoDB`, `TestSessionsExportGolden`, `TestSessionsExportNoDB`, `TestInsightsGolden`, `TestLogsMissingAndTail`.
- Still exit 70: `sessions browse`, export formats other than jsonl, non-empty `insights` reports, and everything past this P3 slice. `hermes logs -f` / `--level` / `--session` / `--since` / `--component` are not ported. P2 long-tail (full 56-step `run_migrations`, official-host clear of `base_url`, platform display / `api_base` aliases, remote lock, TTY color, exhaustive comments, secret hashed names) is still open and must not block P4.
- Not ported yet: command behaviour of everything past this P3 slice; a full schema-version data-migration ladder; lazy-table column/index SQL goldens vs the old inventory dump; Python-process interop (kept out of default `go test`).
