# Running the Go port

The compatibility target is [Hermes Agent v0.23.6](https://github.com/NousResearch/hermes-agent/tree/a6d60eda2aa6d0bf59189a79647ca8e35600a141). The Go runtime and the original TypeScript clients are built separately. The command-line binary can run without a frontend build. The Ink client also needs Node at runtime.

## Build

Use Go 1.27.3. For the clients, use the Node 26.12.1 and pnpm 12.15.0 versions pinned by the upstream package manager lock file. The following commands run from this repository. Set `HERMES_SRC` to an existing checkout containing the pinned commit, or create a separate checkout first.

```sh
export HERMES_SRC="$PWD/../src-hermes"
git clone --depth 1 --branch v0.23.6 https://github.com/NousResearch/hermes-agent.git "$HERMES_SRC"
go build -o dist/hermes ./cmd/hermes
./scripts/build_frontends.sh
```

The build script checks the upstream Git tree, extracts the client build inputs in a temporary directory, and uses the frozen pnpm lockfile. It replaces `dist/ui-tui`, `dist/web`, `dist/frontend-revision` and `dist/LICENSE.upstream`. Keep those files beside the binary when moving the installation.

### Optional clients

The browser application and the desktop client have separate builds. Build the Go binary first, then run either or both commands.

```sh
./scripts/build_webapp.sh
./scripts/build_desktop.sh
```

The browser bundle lives under `dist/webapp`. The desktop script stages a private checkout and patches the executable lookup to prefer the bundled Go runtime when no explicit override is set. Use `./scripts/build_desktop.sh --source` to stop before packaging. On Apple silicon the local application is `dist/desktop/apps/desktop/release/mac-arm64/Hermes.app`. The build uses an ad hoc signature. It has no Apple notarization. Rerun the desktop build after replacing `dist/hermes` to update the copy inside the application.

## Try a separate profile

```sh
export HERMES_HOME="$(mktemp -d)"
./dist/hermes --version
./dist/hermes --help
./dist/hermes dashboard --no-open --port 0
```

Stop the dashboard with Ctrl-C. Set up a provider in that profile before running `./dist/hermes --cli` or `./dist/hermes --tui`. Both can send prompts to the configured provider and run enabled tools. Use a test account and a disposable working directory for evaluation. Environment variables inherited from your shell can also supply credentials.

### More local checks

Run these commands in the same temporary profile. The web application has its own listener and sign-in state. The dashboard uses a separate session token.

```sh
./dist/hermes webapp --status
./dist/hermes webapp --no-open
./dist/hermes journey --help
./dist/hermes update --check
```

The web application prints a private launch link. Keep that link private. The update check contacts the configured Git remote. The source updater checks the requested revision and builds a replacement binary before installing it. The isolated tests exercise a temporary Git repository. Managed installations and service restarts require separate handling.

## Verify

```sh
go vet ./...
go test -timeout 15m ./...
python3 scripts/smoke_frontends.py
python3 scripts/sync_gateway_contracts.py --check
python3 scripts/sync_http_contracts.py --check
python3 scripts/audit_migration.py --check --manifest dist/upstream-scope.jsonl
```

The smoke test runs the built Ink client in a pseudo-terminal, streams replies from a loopback model, checks history on the next turn, and exits the client. It also starts the dashboard, checks a JavaScript asset and uses the page's session token to read the local identity endpoint. It uses a new home directory and requires a Unix terminal environment. It does not test a hosted identity service or exercise every dashboard page.

### Filesystem checkpoints

Checkpointing is opt-in. Start a terminal or TUI session with `--checkpoints`, or set `checkpoints.enabled: true` in the profile's `config.yaml`. The first `write_file`, `patch`, or destructive terminal command in a turn captures the project into a profile-scoped shadow Git repository. The user's Git repository, HEAD, and index remain untouched.

Use `/rollback` to list checkpoints, `/rollback diff <N>` to preview changes, and `/rollback <N>` to restore while preserving later hand edits. `/rollback <N> <file>` restores one file. `/rollback --all <N>` also overwrites later hand edits. Checkpoints are stored under the active profile's `checkpoints/` directory. `checkpoints.max_snapshots`, `checkpoints.max_total_size_mb`, and `checkpoints.max_file_size_mb` control retention. `hermes checkpoints prune` reclaims space after automatic pruning.

The TUI exposes the same operations through `rollback.list`, `rollback.diff`, and `rollback.restore`. Whole-tree TUI restores acquire the transcript lease and rewind the newest turn only when that turn made or followed the selected checkpoint. Unsafe paths, symlink escapes, and nested Git repositories are refused.

With the desktop build in place, run `python3 scripts/smoke_desktop.py`. It checks the packaged executable, launches a local test gateway and verifies ticket exchange. It does not open the desktop window. The frontend smoke test also exercises console confirmation and profile isolation. The Go PDF attachment test uses the system Poppler renderer when `pdftoppm` is available.

For comparisons with the upstream Python package, run the following commands with its dependencies installed in an isolated environment.

```sh
python3 scripts/dump_console.py --check
python3 scripts/dump_slash_prompts.py --check
python3 scripts/dump_web_files.py --check
python3 scripts/dump_web_git.py --check
python3 scripts/sync_locales.py --check
python3 testdata/vault/roundtrip.py "$PWD/dist/hermes"
```

To refresh the [checklist](REMAINING.md), run the following commands after changing handlers or adding evidence to `scripts/remaining_done.tsv`.

```sh
export HERMES_INVENTORY_OUT="$(mktemp)"
go test -count=1 -run '^TestRemainingInventory$' ./internal/cli
python3 scripts/gen_remaining.py "$HERMES_INVENTORY_OUT" "$HERMES_SRC" docs/REMAINING.md
rm "$HERMES_INVENTORY_OUT"
unset HERMES_INVENTORY_OUT
```

The manifest lists every upstream path and its Git object identity. Byte-identical assets count as direct copies. Rewritten behaviors require separate tests. The checklist records the scope of each check. In particular, a mock-provider comparison leaves real provider integration unverified.

## Reading the results

The CLI inventory checks whether a path is registered. A working path may still have unsupported arguments, provider integrations or operating systems. The checklist links each recorded behavior to the test covering it. It also tracks partial implementations and unsupported paths. A passing Go suite covers the checked-in tests only. The file inventory includes upstream documentation, fixtures, libraries, plugins and UI sources, so file counts cannot measure behavioral completion.

## Dashboard files and Git

The local dashboard supports directory browsing, text and media previews, file transfers, Git status and review. The Git tests use a temporary repository and compare 12 responses against the pinned release. Local tests exercise staging, commits, switching branches and restoring files. They simulate GitHub, remote pushes and linked worktree management. These operations can change real files or publish changes when invoked from the dashboard.

## Current limits

- File and Git routes require a local dashboard token and restrict access to allowed local paths. Remote roots, hosted access and authenticated network transports need separate verification. Recursive file removal requires an explicitly configured managed root.

- The browser sign-in export command is excluded. No browser credentials are read during verification.
- Local gateway coverage includes a single profile, authenticated connections, persisted turns and replay within a running owner. Cross-profile administration, interrupted owner recovery and remote delivery still have gaps.
- The default dashboard binds to loopback. Password configuration and OAuth client registration can be tested independently of the hosted login flow. Some API routes and write operations remain unavailable.
- The classic terminal, Ink and dashboard clients have different command paths. Interactive menus, voice, platform integrations and several slash commands still need separate validation.
- Python is used for comparisons, inventory generation and the smoke harness. Upstream Python plugins and every Python helper have yet to be ported or replaced.
