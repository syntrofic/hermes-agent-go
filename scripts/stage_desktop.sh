#!/bin/sh
# Stage only completed products. The temporary copy receives the Go executable
# and local signature before replacing the previous generated tree.
set -eu
root=$(CDPATH='' cd "$(dirname "$0")/.." && pwd -P)
src=$1/apps/desktop
mode=$2
out="$root/dist/desktop"
bin="$root/dist/hermes"
test -x "$bin"
stage=$(mktemp -d "$root/dist/.stage-desktop.XXXXXXXX")
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
dst="$stage/desktop/apps/desktop"
mkdir -p "$dst/node_modules/electron"
cp "$src/package.json" "$dst/"
cp -R "$src/dist" "$dst/"
cp -R "$src/node_modules/electron/dist" "$dst/node_modules/electron/"
cp "$src/node_modules/electron/package.json" "$src/node_modules/electron/path.txt" "$dst/node_modules/electron/"
test -s "$dst/dist/index.html"
test -s "$dst/dist/electron-main.mjs"
test -x "$dst/node_modules/electron/dist/$(cat "$dst/node_modules/electron/path.txt")"
if [ "$mode" = package ]; then
    cp -R "$src/release" "$dst/"
    case $(uname -s) in
        Darwin)
            set -- "$dst"/release/mac*/Hermes.app
            test "$#" = 1
            app=$1
            test -x "$app/Contents/MacOS/Hermes"
            resources="$app/Contents/Resources"
            ;;
        Linux)
            set -- "$dst"/release/linux*-unpacked
            test "$#" = 1 && test -d "$1"
            resources="$1/resources"
            ;;
        *) echo 'Unsupported packaging host' >&2; exit 1;;
    esac
    mkdir -p "$resources/hermes-go"
    cp "$bin" "$resources/hermes-go/hermes"
    if [ "$(uname -s)" = Darwin ]; then
        /usr/bin/codesign --force --deep --sign - --timestamp=none "$app"
        /usr/bin/codesign --verify --deep --strict "$app"
    fi
    "$resources/hermes-go/hermes" --version
fi
cp "$src/../../LICENSE" "$stage/desktop/LICENSE.upstream"
printf '%s\n' 'a6d60eda2aa6d0bf59189a79647ca8e35600a141' >"$stage/desktop/desktop-revision"
if [ -e "$out" ]; then
    test -f "$out/desktop-revision" || { echo "Refusing to replace an unmanaged desktop tree" >&2; exit 1; }
    mv "$out" "$stage/old"
fi
mv "$stage/desktop" "$out" || { if [ -e "$stage/old" ]; then mv "$stage/old" "$out"; fi; exit 1; }
