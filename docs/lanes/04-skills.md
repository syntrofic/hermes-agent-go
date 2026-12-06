# Lane 04 (skills part) — G2 `hermes skills` + G0 plugin-qualified skills

Owner: Hermes 并行 04 (skills worktree). Coordinator: lane 00. Rules: `docs/PARALLEL.md`.
Lane 04 is split three ways (plugins / curator / skills); this file holds the skills part so the
three do not conflict on `docs/lanes/04.md`. Decision IDs here use the `D-04-1xx` range.

## Decisions

- **D-04-101** (shared, harness): `replayOracleHomeSuite` runs each step with cwd = the case temp dir,
  the same cwd `scripts/oracle_home_cases.py` gives the official CLI (`cwd=tmp`). Before this the Go
  replay ran in the package dir, so cwd-sensitive commands (`skills trust` project-root discovery,
  relative output paths) could not match their recordings. All existing suites stay green.
