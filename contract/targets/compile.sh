#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
exec go build -ldflags "-X github.com/chr0nzz/traefik-manager/internal/launcher.testMonitor=once" -o "$1" ./cmd/traefik-manager
