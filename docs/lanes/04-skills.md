# Lane 04 (skills part) — G2 `hermes skills` + G0 plugin-qualified skills

Owner: Hermes 并行 04 (skills worktree). Coordinator: lane 00. Rules: `docs/PARALLEL.md`.
Lane 04 is split three ways (plugins / curator / skills); this file holds the skills part so the
three do not conflict on `docs/lanes/04.md`. Decision IDs here use the `D-04-1xx` range.

## Decisions

- **D-04-101** (shared, harness): `replayOracleHomeSuite` runs each step with cwd = the case temp dir,
  the same cwd `scripts/oracle_home_cases.py` gives the official CLI (`cwd=tmp`). Before this the Go
  replay ran in the package dir, so cwd-sensitive commands (`skills trust` project-root discovery,
  relative output paths) could not match their recordings. All existing suites stay green.
- **D-04-102** (shared, harness): watched values spell the case temp dir `<TMP>` in both the recorder
  (`_tmp_masked`) and the replay (`tmpMasked`), as stdout already does. Needed for files that store
  absolute paths (`skills.trusted_project_dirs`). No existing golden contains a temp path, so none change.
- **D-04-103** (skills sync dirs): satisfied by lane 00 `#46` / D-00-002.
  `BundledSkillsDir` / `OptionalSkillsDir` in `internal/skills/sync_skills.go`: use
  `HERMES_BUNDLED_SKILLS` / `HERMES_OPTIONAL_SKILLS` when set, otherwise materialize the embedded
  `internal/skills/bundled` tree (optional without env → empty cache dir + provenance index).
  Shared entrypoint stays `skills.SyncSkills(say func(string)) SyncResult`. Skills PRs that still
  ship env-only stubs must drop them when merging `origin/main` so the symbols are not redefined.
