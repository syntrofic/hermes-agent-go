#!/bin/sh
# Regenerate docs/REMAINING.md from the Go CLI tree + scripts/remaining_done.tsv.
set -e
cd "$(dirname "$0")/.."
inv=$(mktemp)
HERMES_INVENTORY_OUT="$inv" go test ./internal/cli -run 'TestRemainingInventory$' -count=1 >/dev/null
python3 scripts/gen_remaining.py "$inv" "${HERMES_SRC:-../src-hermes}" docs/REMAINING.md
rm -f "$inv"
