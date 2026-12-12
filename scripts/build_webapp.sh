#!/bin/sh
# Build the upstream browser-hosted renderer in a private archive. Leave
# the Desktop/Electron and TUI workspaces and native dependencies alone.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
src=${HERMES_SRC:-"$root/src-hermes"}
revision=a6d60eda2aa6d0bf59189a79647ca8e35600a141
[ "$(git -C "$src" rev-parse "$revision^{tree}")" = 2ff79868c0292a25e97655bb836fc5d36c1839a8 ] || {
  echo 'Missing pinned Hermes source v0.23.6.' >&2
  exit 1
}
[ "$(node -v)" = v26.12.1 ] && [ "$(pnpm --version)" = 12.15.0 ] || {
  echo 'Expected node 26.12.1 and pnpm 12.15.0 from pm/lock.json' >&2
  exit 1
}
mkdir -p "$root/dist"
tmp=$(mktemp -d "$root/dist/.webapp.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
git -C "$src" archive --format=tar "$revision" apps web ui-tui tests-js .npmrc package.json scripts/build \
  pnpm-lock.yaml pnpm-workspace.yaml assets pm/lock.json pyproject.toml uv.lock LICENSE locales > "$tmp/input.tar"
mkdir "$tmp/src"
cd "$tmp/src"
tar -xf ../input.tar
export CI=1 GITHUB_SHA="$revision" pnpm_config_ignore_scripts=true
pnpm --filter 'hermes...' install --frozen-lockfile --ignore-scripts
node scripts/build/webapp.mjs --source "$PWD" --out "$tmp/webapp"
test -s "$tmp/webapp/index.html"
test -s "$tmp/webapp/renderer-manifest.json"
printf '%s\n' "$revision" > "$tmp/webapp/.hermes-go-revision"
cp LICENSE "$tmp/webapp/LICENSE.upstream"
dst="$root/dist/webapp"
if [ -e "$dst" ] || [ -L "$dst" ]; then mv "$dst" "$tmp/old"; fi
mv "$tmp/webapp" "$dst" || {
  if [ -e "$tmp/old" ]; then mv "$tmp/old" "$dst"; fi
  exit 1
}
