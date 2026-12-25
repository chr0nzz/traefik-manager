#!/bin/sh
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
pid=
trap 'test -z "$pid" || kill "$pid" 2>/dev/null || true; rm -rf "$work"' EXIT
(cd "$here/.." && go build -o "$work/v2-bin" ./cmd/tma)
"$here/targets/compile.sh" "$work/tm"
(cd "$here/agent-v1" && go build -o "$work/v1-bin" .)
port=${AGENT_PORT:-18090}
for which in v1 v2; do
    mkdir -p "$work/$which/config"
    printf 'http:\n  routers:\n    web: {rule: "Host(`web.example.com`)", service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: "http://10.0.0.1"}]}}\n' > "$work/$which/config/dynamic.yml"
    printf 'certificatesResolvers:\n  le: {acme: {email: a@example.com}}\n' > "$work/$which/traefik.yml"
    env -i PATH="$PATH" TMA_API_KEY=contract-agent-main-key TMA_PORT="$port" TMA_RATE_LIMIT=0 CONFIG_PATH="$work/$which/config" \
        BACKUP_DIR="$work/$which/backups" STATIC_CONFIG_PATH="$work/$which/traefik.yml" TRAEFIK_API_URL=http://127.0.0.1:1 "$work/$which-bin" 2> "$work/$which.log" &
    pid=$!
    for _ in 1 2 3 4 5 6 7 8 9 10; do
        curl -fs "http://127.0.0.1:$port/health" > /dev/null && break
        sleep 0.3
    done
    mode=check
    test "$which" = v2 || mode=record
    (cd "$here" && TM_GO_BIN="$work/tm" go run . "$mode" -only 50 -start "$here/targets/go.sh" -spec warn -recorded "$work/answers" \
        -agent "http://127.0.0.1:$port" -agent-key contract-agent-main-key) || true
    kill "$pid"
    wait "$pid" 2>/dev/null || true
    pid=
done
