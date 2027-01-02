package tlsnames

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var handshakeVersions = []string{"2.11.25", "2.11.26", "2.11.64", "2.11.65", "2.11.66", "3.3.7", "3.4.0", "3.4.1", "3.4.3", "3.5.0", "3.6.25", "3.7.0", "3.7.6", "3.7.7", "3.7.20", "3.7.21", "3.7.22", "3.7.23",
	"3.8.0", "3.8.1", "3.8.2", "3.8.3"}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", args[0], err, out)
	}
	return strings.TrimSpace(string(out))
}

func profileOf(i int) string { return fmt.Sprintf("curve%d", i) }

func dynamicFile(names []string) string {
	var routers, options strings.Builder
	add := func(router, profile string) {
		fmt.Fprintf(&routers, "    %s:\n      rule: Host(`%s.test`)\n      entryPoints: [secure]\n      service: s\n      tls: %s\n", router, router, profile)
	}
	add("plain", "{}")
	for i, name := range names {
		id := profileOf(i)
		add(id, "{options: "+id+"}")
		fmt.Fprintf(&options, "    %s: {curvePreferences: [%s, X25519]}\n", id, name)
	}
	return "http:\n  routers:\n" + routers.String() + "  services:\n    s: {loadBalancer: {servers: [{url: 'http://127.0.0.1:8080'}]}}\ntls:\n  options:\n" + options.String()
}

func TestCurvesOfRealTraefikVersions(t *testing.T) {
	if os.Getenv("TM_TRAEFIK_HANDSHAKES") == "" {
		t.Skip("set TM_TRAEFIK_HANDSHAKES=1 to start one Traefik container per version")
	}
	names := append([]string{"nonsense"}, curves...)
	for _, version := range handshakeVersions {
		t.Run(version, func(t *testing.T) {
			dir := t.TempDir()
			os.Chmod(dir, 0o755)
			os.WriteFile(filepath.Join(dir, "dynamic.yml"), []byte(dynamicFile(names)), 0o644)
			box := fmt.Sprintf("tm-pq-table-%d-%s", os.Getpid(), strings.ReplaceAll(version, ".", "-"))
			t.Cleanup(func() { exec.Command("docker", "rm", "-f", box).Run() })
			docker(t, "run", "-d", "--name", box, "-p", "127.0.0.1::8443", "-v", dir+":/etc/dyn:ro", "traefik:v"+version, "--entrypoints.secure.address=:8443",
				"--providers.file.directory=/etc/dyn", "--accesslog=true", "--accesslog.format=json", "--log.level=WARN")
			addr := docker(t, "port", box, "8443")
			dial := func(host string, offered ...tls.CurveID) (tls.CurveID, error) {
				d := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 3 * time.Second}, Config: &tls.Config{ServerName: host + ".test", InsecureSkipVerify: true, CurvePreferences: offered}}
				conn, err := d.Dial("tcp", addr)
				if err != nil {
					return 0, err
				}
				defer conn.Close()
				req, _ := http.NewRequest("GET", "https://"+host+".test/", nil)
				req.Write(conn)
				conn.SetReadDeadline(time.Now().Add(3 * time.Second))
				io.ReadAll(io.LimitReader(conn, 64))
				return conn.(*tls.Conn).ConnectionState().CurveID, nil
			}
			var err error
			for range 60 {
				if _, err = dial(profileOf(1), tls.X25519); err == nil {
					break
				}
				time.Sleep(500 * time.Millisecond)
			}
			if err != nil {
				t.Fatalf("not ready: %v\n%s", err, docker(t, "logs", box))
			}
			want := SupportOf(version)
			for i, name := range names {
				_, err := dial(profileOf(i), tls.X25519)
				if accepts := err == nil; accepts != want.Accepts(name) {
					t.Errorf("%s: accepted %v (%v)", name, accepts, err)
				}
			}
			_, err = dial("plain", tls.X25519MLKEM768)
			if offers := err == nil; offers != want.Default {
				t.Errorf("offers post-quantum by default: %v (%v)", offers, err)
			}
			if _, err := dial("plain", tls.X25519); err != nil {
				t.Errorf("a classic client without a profile: %v", err)
			}
			time.Sleep(300 * time.Millisecond)
			logs := []byte(docker(t, "logs", box))
			if got := bytes.Contains(logs, []byte(`"TLSCurve"`)); got != want.LogsCurve {
				t.Errorf("TLSCurve in the access log: %v", got)
			}
			if got := bytes.Contains(logs, []byte("not post-quantum")); got != want.Warns {
				t.Errorf("warning in the log: %v", got)
			}
		})
	}
}
