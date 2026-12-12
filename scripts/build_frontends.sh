#!/bin/sh
# Rebuild the unmodified upstream clients alongside the Go binary. All dependency
# installs happen in a private archive checkout, never in the user's clone.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
src=${HERMES_SRC:-"$root/src-hermes"}
revision=a6d60eda2aa6d0bf59189a79647ca8e35600a141
tree=2ff79868c0292a25e97655bb836fc5d36c1839a8
[ "$(git -C "$src" rev-parse "$revision^{tree}")" = "$tree" ] || { echo "Missing pinned Hermes source v0.23.6" >&2; exit 1; }
[ "$(node -v)" = v26.12.1 ] && [ "$(pnpm --version)" = 12.15.0 ] || {
    echo 'Expected node 26.12.1 and pnpm 12.15.0 from pm/lock.json' >&2; exit 1;
}
mkdir -p "$root/dist"
tmp=$(mktemp -d "$root/dist/.frontends.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
git -C "$src" archive --format=tar "$revision" ui-tui apps web tests-js .npmrc package.json \
  scripts/build scripts/generate-icons.mjs scripts/generate_icons.py pnpm-lock.yaml \
  pnpm-workspace.yaml assets pm/lock.json pyproject.toml uv.lock LICENSE > "$tmp/input.tar"
mkdir "$tmp/src"
cd "$tmp/src"
tar -xf ../input.tar
export CI=1
pnpm --filter 'hermes-tui...' --filter 'web...' install --frozen-lockfile --ignore-scripts
node scripts/build/tui.mjs --source "$PWD" --out "$tmp/ui-tui"
node scripts/build/web.mjs --source "$PWD" --icons "$PWD" --out "$tmp/web"
test -s "$tmp/ui-tui/dist/entry.js"
test -s "$tmp/web/index.html"
cp LICENSE "$tmp/LICENSE.upstream"
printf '%s\n' "$revision" > "$tmp/frontend-revision"
cd "$tmp"
for item in ui-tui web LICENSE.upstream frontend-revision; do
    dst="$root/dist/$item"
    if [ -e "$dst" ] || [ -L "$dst" ]; then
        mv "$dst" "previous-$item"
    fi
    mv "$item" "$dst" || { if [ -e "previous-$item" ]; then mv "previous-$item" "$dst"; fi; exit 1; }
done
