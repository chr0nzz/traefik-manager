package versiontest

import (
	"bytes"

	"github.com/chr0nzz/traefik-manager/internal/version"
)

const Recorded = "1.17.1"

func Ours(recorded []byte) []byte {
	return bytes.ReplaceAll(recorded, []byte(Recorded), []byte(version.App))
}
