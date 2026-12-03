# STATUS

Upstream baseline: Hermes Agent v0.23.6 (`a6d60eda2aa6d0bf59189a79647ca8e35600a141`). License MIT.

## Phase progress
| Phase | State |
|---|---|
| P0 inventory, goldens, PARITY/PLAN, skeleton | done |
| P1 CLI shell (argparse + command tree) | in progress |
| P2–P11 | not started |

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
