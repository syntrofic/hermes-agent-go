Official v0.23.6 typography recorded 2026-12-07 (Asia/Tokyo) with a private
copy of the oracle venv (`uv venv` + the same frozen requirements) at
`/workspace/hermes-go-engineer/par/07/tmp/venv`, official sources from
`par/07/tmp/src-copy` (tag `a6d60eda`, v0.23.6). Isolated `HERMES_HOME`
was `par/07/tmp/rec-home`. The shared `oracle/venv` was not used as the
install target.

- `hermes acp --setup` (non-TTY): exit 1, official `_require_tty("model")` typography.
- `hermes acp --setup-browser` first run: exit 0; official PM also bootstraps
  the isolated Python runtime (these stderr lines) and stages `chromium-1254`
  with `INSTALLATION_COMPLETE` plus `chrome-linux64/chrome` under `$HERMES_HOME/tools`.
  The Go port implements Chromium ensure itself and stays silent on success
  (it does not emit or fake the Python-runtime bootstrap lines).
- `hermes acp --setup-browser --yes` after that: exit 0, empty stdout/stderr.
