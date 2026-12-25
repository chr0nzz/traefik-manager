#!/bin/sh
set -eu
cd "$TM_REPO"
bin="${TM_GO_BIN:-}"
if [ -z "$bin" ]; then
    bin="$HOME/traefik-manager"
    contract/targets/compile.sh "$bin"
fi
export GUNICORN_BIND="127.0.0.1:${TM_PORT}" TM_APP_DIR="$TM_REPO"
exec "$bin"
