# Upstream file inventory

Hermes Agent v0.23.6 at `a6d60eda2aa6d0bf59189a79647ca8e35600a141` has 28,401 tracked paths.
The Git tree is `2ff79868c0292a25e97655bb836fc5d36c1839a8`.

This table counts all source files, tests, assets, symlinks and submodules.
The identical column only credits direct copies with verified content and mode.
Unverified includes both Go translations and outstanding work. File counts
do not establish behavioral equivalence. See [REMAINING](REMAINING.md) for checks.

Run `python3 scripts/audit_migration.py --manifest /tmp/hermes-scope.jsonl --check`
with `HERMES_SRC` pointing to a checkout containing the pinned commit.
Each JSON line records a source path, Git object, mode, type and verification status.

| Directory | Paths | Python | TS / TSX | Identical | Unverified |
| --- | ---: | ---: | ---: | ---: | ---: |
| (root) | 79 | 34 | 0 | 1 | 78 |
| .github | 73 | 0 | 0 | 0 | 73 |
| acp_adapter | 22 | 22 | 0 | 0 | 22 |
| agent | 521 | 520 | 0 | 0 | 521 |
| approval | 39 | 39 | 0 | 0 | 39 |
| apps | 5275 | 5 | 4875 | 0 | 5275 |
| assets | 10 | 0 | 0 | 0 | 10 |
| bots | 22 | 20 | 0 | 0 | 22 |
| browser | 16 | 16 | 0 | 0 | 16 |
| contributors | 3336 | 0 | 0 | 0 | 3336 |
| cron | 70 | 69 | 0 | 0 | 70 |
| docker | 26 | 1 | 0 | 0 | 26 |
| evals | 343 | 168 | 8 | 0 | 343 |
| gateway | 441 | 437 | 0 | 0 | 441 |
| hermes_agent | 7 | 7 | 0 | 0 | 7 |
| hermes_cli | 942 | 934 | 0 | 0 | 942 |
| hermes_platform | 18 | 17 | 0 | 0 | 18 |
| locales | 35 | 0 | 0 | 35 | 0 |
| nix | 26 | 2 | 0 | 0 | 26 |
| optional-mcps | 66 | 0 | 0 | 66 | 0 |
| optional-skills | 820 | 101 | 17 | 0 | 820 |
| persistence | 170 | 170 | 0 | 0 | 170 |
| plugin-catalog | 2789 | 0 | 0 | 0 | 2789 |
| plugins | 482 | 306 | 0 | 0 | 482 |
| pm | 65 | 59 | 0 | 0 | 65 |
| providers | 4 | 3 | 0 | 0 | 4 |
| scripts | 358 | 201 | 0 | 0 | 358 |
| session_rules | 18 | 18 | 0 | 0 | 18 |
| skills | 308 | 51 | 0 | 308 | 0 |
| speech | 37 | 33 | 0 | 0 | 37 |
| terminal_backends | 48 | 48 | 0 | 0 | 48 |
| tests | 9704 | 9551 | 1 | 0 | 9704 |
| tests-js | 59 | 0 | 24 | 0 | 59 |
| tools | 283 | 280 | 0 | 0 | 283 |
| tui_gateway | 132 | 131 | 0 | 0 | 132 |
| ui-tui | 680 | 4 | 659 | 0 | 680 |
| utils | 10 | 9 | 0 | 0 | 10 |
| web | 286 | 0 | 272 | 0 | 286 |
| website | 781 | 7 | 5 | 0 | 781 |
| **All** | 28401 | 13263 | 5861 | 410 | 27991 |
