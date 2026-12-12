#!/bin/sh
# Reproduce the desktop frontend from a pinned archive without modifying
# the upstream checkout, the installed app, keychains or global node tools.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
src=${HERMES_SRC:-"$root/src-hermes"}
revision=a6d60eda2aa6d0bf59189a79647ca8e35600a141
mode=package
if [ "$#" = 1 ] && [ "$1" = --source ]; then mode=source; elif [ "$#" != 0 ]; then exit 2; fi
test -x "$root/dist/hermes" || { echo 'Build dist/hermes first.' >&2; exit 1; }
test "$(git -C "$src" rev-parse "$revision^{tree}")" = 2ff79868c0292a25e97655bb836fc5d36c1839a8
[ "$(node -v)" = v26.12.1 ] && [ "$(pnpm --version)" = 12.15.0 ] || {
    echo 'Expected node 26.12.1 and pnpm 12.15.0 from pm/lock.json' >&2; exit 1;
}
tmp=$(mktemp -d "$root/dist/.desktop.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' HUP INT TERM
git -C "$src" archive "$revision" ui-tui apps web tests-js .npmrc package.json scripts \
  pnpm-lock.yaml pnpm-workspace.yaml assets pm/lock.json pyproject.toml uv.lock LICENSE locales > "$tmp/input.tar"
mkdir "$tmp/src"
cd "$tmp/src"
tar -xf ../input.tar
export CI=1 GITHUB_SHA="$revision" CSC_IDENTITY_AUTO_DISCOVERY=false
unset CSC_LINK CSC_KEY_PASSWORD APPLE_API_KEY APPLE_API_KEY_ID APPLE_API_ISSUER APPLE_ID APPLE_APP_SPECIFIC_PASSWORD
node "$root/scripts/desktop_client.mjs" "$PWD"
pnpm --filter 'hermes...' --filter 'hermes-tui...' --filter 'web...' install --frozen-lockfile --ignore-scripts
node scripts/build/electron-runtime.mjs --source "$PWD"
pnpm --dir apps/desktop run build
if [ "$mode" = package ]; then pnpm --dir apps/desktop run builder --dir; fi
"$root/scripts/stage_desktop.sh" "$PWD" "$mode"
