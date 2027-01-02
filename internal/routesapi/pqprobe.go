package routesapi

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"time"
)

const (
	probeWait    = 3 * time.Second
	probeTook    = "accepted"
	probeRefused = "refused"
	probeUnknown = "unknown"
)

func handshake(ctx context.Context, address, name string, curves ...tls.CurveID) string {
	ctx, cancel := context.WithTimeout(ctx, probeWait)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return probeUnknown
	}
	defer conn.Close()
	err = tls.Client(conn, &tls.Config{ServerName: name, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, CurvePreferences: curves}).HandshakeContext(ctx)
	var alert tls.AlertError
	var remote *net.OpError
	switch {
	case err == nil:
		return probeTook
	case errors.As(err, &alert), errors.As(err, &remote) && remote.Op == "remote error", strings.Contains(err.Error(), "remote error: tls:"):
		return probeRefused
	}
	return probeUnknown
}

func classicHandshake(ctx context.Context, address, name string) string {
	return handshake(ctx, address, name, tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521)
}

func quantumHandshake(ctx context.Context, address, name string) string {
	return handshake(ctx, address, name, tls.X25519MLKEM768)
}
