# STATUS

Upstream baseline: Hermes Agent v0.23.6 (`a6d60eda2aa6d0bf59189a79647ca8e35600a141`). License MIT.

## Phase progress
| Phase | State |
|---|---|
| P0 inventory, goldens, PARITY/PLAN, skeleton | done |
| P1 CLI shell (argparse + command tree) | **done** (see results below); remaining P1 residue listed in PARITY.md §A |
| P2 home/config | **P2b done** (read/write/show/env/profile/hints/version); remaining: check/migrate, edit golden, managed/moa/route-guard/secret-refs |
| P3–P11 | not started |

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
- Still exit 70: `config check` / `config migrate` (and all non-config commands except completion/help/version).
- Not ported yet: command behaviour of everything past P2 except the items above.
