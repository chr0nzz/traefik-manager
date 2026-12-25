#!/bin/sh
set -eu
v1="$(python3 -I "$TM_REPO/contract/tools/host_v1.py" --unpack)"
cd "$v1"
export GUNICORN_BIND="127.0.0.1:${TM_PORT}" WEB_CONCURRENCY=1 GUNICORN_THREADS=4 PYTHONDONTWRITEBYTECODE=1
exec gunicorn --config gunicorn.conf.py --pythonpath "$TM_REPO/contract/targets" python_app:app
