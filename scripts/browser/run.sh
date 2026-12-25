#!/usr/bin/env bash
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"
IMAGE="${1:-}"
SHOTS="${TM_SHOTS:-}"
NAME="tm-browser-$$"
WORK="$(mktemp -d)"
OWN_IMAGE=""

cleanup() {
  docker rm -f "$NAME-app" "$NAME-stub" >/dev/null 2>&1 || true
  docker network rm "$NAME" >/dev/null 2>&1 || true
  docker run --rm --network none -v "$WORK:/w" --entrypoint sh "${IMAGE:-none}" -c 'rm -rf /w/* /w/.[!.]*' >/dev/null 2>&1 || true
  rm -rf "$WORK"
  if [ -n "$OWN_IMAGE" ]; then docker image rm "$OWN_IMAGE" >/dev/null 2>&1 || true; fi
}
trap cleanup EXIT

if [ -z "$IMAGE" ]; then
  OWN_IMAGE="$NAME:check"
  IMAGE="$OWN_IMAGE"
  docker build -q -t "$IMAGE" "$REPO" >/dev/null
fi

(cd "$REPO/contract" && CGO_ENABLED=0 go build -o "$WORK/stub" .)
docker network create --internal "$NAME" >/dev/null

start() {
  local kind="$1" place="$WORK/$2"
  shift 2
  docker rm -f "$NAME-app" "$NAME-stub" >/dev/null 2>&1 || true
  node "$HERE/data.mjs" "$place" "$kind"
  mkdir -p "$place/ca"
  chmod 0755 "$WORK" "$place"
  docker run -d --name "$NAME-stub" --network "$NAME" --network-alias stub --user "$(id -u):$(id -g)" -v "$WORK/stub:/stub:ro" \
    -v "$place/fixture:/fixture:ro" -v "$place/ca:/ca" --entrypoint /stub "$IMAGE" serve -listen 0.0.0.0:9000 -fixture /fixture -ca /ca/ca.pem >/dev/null
  for _ in $(seq 100); do [ -s "$place/ca/ca.pem" ] && break; sleep 0.1; done
  docker run -d --name "$NAME-app" --network "$NAME" -v "$place/files:/config" -v "$place/ca:/ca:ro" \
    -e SETTINGS_PATH=/config/manager.yml -e CONFIG_DIR=/config/dynamic -e STATIC_CONFIG_PATH=/config/traefik.yml -e BACKUP_DIR=/config/backups \
    -e SECRET_KEY=browser-test-secret-0123456789abcdef0123456789abcdef -e COOKIE_SECURE=false -e LOGIN_FAILURE_LIMIT=100 \
    -e HTTP_PROXY=http://stub:9000 -e HTTPS_PROXY=http://stub:9000 -e NO_PROXY=stub,127.0.0.1,localhost -e REQUESTS_CA_BUNDLE=/ca/ca.pem -e SSL_CERT_FILE=/ca/ca.pem \
    "$@" "$IMAGE" >/dev/null
  ADDRESS="http://$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$NAME-app"):5000"
  for _ in $(seq 200); do curl -fsS -o /dev/null "$ADDRESS/api/health" 2>/dev/null && return
    curl -fsS -o /dev/null "$ADDRESS/tm/api/health" 2>/dev/null && return; sleep 0.2; done
  docker logs "$NAME-app" | tail -30
  echo "Traefik Manager did not start" >&2
  exit 1
}

failed=0
run() { "$@" || failed=1; }

for part in ${TM_BROWSER_PARTS:-again walk base hostile}; do
  case "$part" in
    again)
      docker create --name "$NAME-app" "$IMAGE" >/dev/null
      docker cp -q "$NAME-app:/usr/local/bin/traefik-manager" "$WORK/traefik-manager"
      docker cp -q "$NAME-app:/app" "$WORK/again"
      docker rm -f "$NAME-app" >/dev/null
      run node "$HERE/again.mjs" "$WORK/traefik-manager" "$WORK/again"
      ;;
    walk)
      start plain walk
      run node "$HERE/walk.mjs" "$ADDRESS" ${SHOTS:+"$SHOTS"}
      ;;
    base)
      start plain base -e BASE_PATH=/tm
      TM_WALK=de-dark-desktop run node "$HERE/walk.mjs" "$ADDRESS/tm"
      ;;
    hostile)
      start hostile hostile
      run node "$HERE/hostile.mjs" "$ADDRESS" ${SHOTS:+"$SHOTS"}
      ;;
  esac
  if [ "$failed" = 1 ] && [ -n "${TM_LOGS:-}" ] && [ "$part" != again ]; then docker logs "$NAME-app" > "$TM_LOGS" 2>&1; fi
done
exit "$failed"
