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

- **D-04-103** (skills sync dirs): satisfied by lane 00 `#46` / D-00-002 on main.
  `BundledSkillsDir` / `OptionalSkillsDir` (`internal/skills/sync_skills.go`): env
  `HERMES_BUNDLED_SKILLS` / `HERMES_OPTIONAL_SKILLS` when set, else materialize the embedded
  `internal/skills/bundled` tree (optional falls back to an empty cache dir + index).
  Shared interface unchanged: `skills.SyncSkills(say func(string)) SyncResult`.
- **D-04-103** (skills sync): Go does not embed the official `skills/` / `optional-skills/` trees.
  `BundledSkillsDir` / `OptionalSkillsDir` read only `HERMES_BUNDLED_SKILLS` / `HERMES_OPTIONAL_SKILLS`
  (relative values resolve against cwd); unset means an empty layer. Matches the D148 “no vendored
  tree” precedent. Lanes that need a default tree (00 profile create, 10 update) should set the env
  or vendor the trees separately — propose embedding/vendoring (~18MB) to the coordinator if wanted.
  Shared interface used: `skills.SyncSkills(say func(string)) SyncResult`.
- **D-04-104** (skills local state): `hermes skills` usage, `trust`/`untrust`, `tap`/`tap add|list|remove`,
  `snapshot` usage + `snapshot export`. Hub state under `skills/.hub/` (lock flock, taps, audit log).
  Project trust writes `skills.trusted_project_dirs` via config save. Oracle: `skills_local.json`.
- **D-04-105** (bundled ops): `list`, `list-modified`, `diff`, `reset`, `opt-out`, `opt-in`,
  `repair-official` plus `internal/skills` sync/bundled engine (CPython 3.14 rglob order via
  `pyRglobName`, Path component sort, dir_hash/content_hash). Oracle: `skills_bundled.json`.
- **D-04-106** (uninstall): `skills uninstall` with lock-path normalize/resolve guards
  (`NormalizeBundlePath` / `ResolveLockInstallPath`) matching official path-escape refusal.
  Oracle: `skills_uninstall.json`.

- **D-04-107** (audit + config gate): `skills audit` / `audit --deep` via `internal/skills` guard
  (RE2-safe THREAT_PATTERNS subset, format_scan_report / should_allow_install / trust resolve) and
  AST deep-scan empty report; `skills config` non-TTY refuse matches official `_require_tty`.
  Interactive curses checklist for config still stubbed on TTY. Oracle: `skills_audit_config.json`.

- **D-04-108** (`skills check`): offline statuses (`orphaned`, `invalid_install`, empty) match
  official; live hash compare uses optional `SkillFetcher` (nil → `unavailable`) until hub
  source adapters are wired. Oracle: `skills_check.json`.
- **D-04-108** (`skills check`): offline statuses (`orphaned`, `invalid_install`, empty) match
  official; live hash compare uses optional `SkillFetcher` (nil → `unavailable`) until hub
  source adapters are wired. Oracle: `skills_check.json`.
- **D-04-109** (skills hub offline): `search` / `browse` / `inspect` / `install` / `update` /
  `publish` (missing-path) / `snapshot import` (taps/empty) replay
  `testdata/golden/oracle/skills_hub_offline.json` (`TestSkillsHubOfflineMatchOfficial`).
  Official optional tree via `HERMES_OPTIONAL_SKILLS` (hermetic). Network URL/git install and
  full publish deferred; Rich table gains `Column.Width` / `MaxWidth` / `Overflow=fold`.
