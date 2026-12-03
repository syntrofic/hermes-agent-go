#!/usr/bin/env bash
# Regenerate testdata/golden from the original Python hermes (the "oracle").
# Prereqs: upstream checkout at $SRC at the baseline tag; venv from `uv sync --frozen --python 3.14`
#   UV_PROJECT_ENVIRONMENT=$ORACLE/venv uv sync --frozen --python 3.14   (run inside $SRC)
set -euo pipefail
BASE=${BASE:-/workspace/hermes-go-engineer}
SRC=${SRC:-$BASE/src-hermes}
ORACLE=${ORACLE:-$BASE/oracle}
export HERMES_HOME=${HERMES_HOME:-$ORACLE/home}
mkdir -p "$HERMES_HOME"
cd "$SRC"
python3 "$BASE/hermes-agent-go/scripts/crawl_help.py"          # cli-help/*.txt (edit paths inside)
"$ORACLE/venv/bin/python" "$BASE/hermes-agent-go/scripts/dump_argparse.py"   # cli_spec.json
echo "see scripts/*.py for the remaining dumps (slash commands, config, env, tools, state schema)"
