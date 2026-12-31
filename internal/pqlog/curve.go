package pqlog

import (
	"strconv"
	"strings"
)

type kind int

const (
	unknownKind kind = iota
	postQuantum
	classic
)

var classicCurves = map[string]bool{"x25519": true, "curvep224": true, "curvep256": true, "curvep384": true, "curvep521": true, "p-256": true, "p-384": true, "p-521": true,
	"secp256r1": true, "secp384r1": true, "secp521r1": true, "x448": true}

func kindOf(curve string) kind {
	name := strings.ToLower(curve)
	switch {
	case strings.Contains(name, "mlkem"), strings.Contains(name, "kyber"):
		return postQuantum
	case classicCurves[name]:
		return classic
	}
	digits, numbered := strings.CutPrefix(name, "curveid(")
	id, err := strconv.ParseUint(strings.TrimSuffix(digits, ")"), 10, 16)
	switch {
	case !numbered || err != nil:
		return unknownKind
	case id >= 0x0200 && id <= 0x0202, id >= 0x11eb && id <= 0x11ee, id == 0x6399, id == 0x639a:
		return postQuantum
	case id >= 1 && id <= 41, id >= 256 && id <= 260:
		return classic
	}
	return unknownKind
}

func KindName(curve string) string {
	switch kindOf(curve) {
	case postQuantum:
		return "pq"
	case classic:
		return "classic"
	}
	return ""
}
