# Upstream

- Project: Hermes Agent by Nous Research — https://github.com/NousResearch/hermes-agent
- License: MIT, Copyright (c) 2025 Nous Research (see `LICENSE`, identical to upstream)
- Parity baseline: release **v0.23.6** (published 2026-12-02 UTC), commit `a6d60eda2aa6d0bf59189a79647ca8e35600a141`
- `main` at inventory time (2026-12-04 JST): `a789234d31af86de37fed4466cbcc6774ba0415b` (78 commits after v0.23.6)
- Golden data in `testdata/golden/` was generated from v0.23.6 run in an isolated `HERMES_HOME` against a local mock OpenAI-compatible server. No real credentials were used. Regenerate with `scripts/regen_golden.sh` after bumping the baseline.

This repository is an independent Go reimplementation. It is not affiliated with or endorsed by Nous Research.
