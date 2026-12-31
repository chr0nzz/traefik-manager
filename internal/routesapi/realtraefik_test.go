package routesapi

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/agentcfg"
	"github.com/chr0nzz/traefik-manager/internal/readiness"
	"github.com/chr0nzz/traefik-manager/internal/routes"
	"github.com/chr0nzz/traefik-manager/internal/tlsnames"
	"github.com/chr0nzz/traefik-manager/internal/traefikapi"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const scenarios = 150

func pick(r *rand.Rand, list ...string) string { return list[r.Intn(len(list))] }

func someRule(r *rand.Rand, depth int) string {
	atom := func() string {
		if r.Intn(3) > 0 {
			return "Host(`" + pick(r, "tm.test", "tm.test", "TM.test", "b.test", "c.test") + "`)"
		}
		return pick(r, "PathPrefix(`/`)", "Path(`/x`)", "ClientIP(`0.0.0.0/0`)", "Method(`GET`)", "Host(`*.test`)", "Host(`*.nope.test`)", "HostRegexp(`^tm`)", "HostRegexp(`^nope$`)", "HostRegexp(`^.+\\.test$`)", "HostRegexp(`{sub:[a-z]+}.test`)")
	}
	if depth == 0 || r.Intn(5) < 2 {
		return atom()
	}
	a, b := someRule(r, depth-1), someRule(r, depth-1)
	switch r.Intn(6) {
	case 0:
		return "!(" + a + ")"
	case 1, 2, 3:
		return "(" + a + ") || (" + b + ")"
	}
	return "(" + a + ") && (" + b + ")"
}

type realTraefik struct {
	t    *testing.T
	name string
}

func (tr *realTraefik) docker(args ...string) string {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		tr.t.Fatalf("docker %s: %s", args[0], out)
	}
	return strings.TrimSpace(string(out))
}

func startTraefik(t *testing.T, image string, static []string, files map[string]string) *realTraefik {
	tr := &realTraefik{t: t, name: "tm-test-" + randomHex()[:8]}
	dir := t.TempDir()
	os.Chmod(dir, 0o755)
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", tr.name).Run() })
	tr.docker(append([]string{"run", "-d", "--name", tr.name, "-v", dir + ":/dyn:ro", image, "--providers.file.directory=/dyn", "--api.insecure=true", "--entrypoints.traefik.address=:8080"}, static...)...)
	return tr
}

func (tr *realTraefik) address() string {
	return tr.docker("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", tr.name)
}

func fromTraefik(t *testing.T, at, path string) (list []any) {
	for range 100 {
		if resp, err := http.Get("http://" + at + ":8080" + path + "?per_page=5000"); err == nil {
			var body bytes.Buffer
			body.ReadFrom(resp.Body)
			resp.Body.Close()
			v, _ := agentcfg.DecodeJSON(body.Bytes())
			if list, _ = v.([]any); resp.StatusCode == 200 && len(list) > 3 {
				return list
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("no answer for %s", path)
	return nil
}

func plainMap(v any) (m map[string]any) {
	raw, _ := json.Marshal(traefikapi.Plain(v))
	json.Unmarshal(raw, &m)
	return m
}

func oldDevice(address, host string, paths ...string) (refused string) {
	conn, err := net.DialTimeout("tcp", address, 3*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	c := tls.Client(conn, &tls.Config{ServerName: host, InsecureSkipVerify: true, CurvePreferences: []tls.CurveID{tls.X25519, tls.CurveP256}})
	var alert tls.AlertError
	if err := c.Handshake(); errors.As(err, &alert) || err != nil && strings.Contains(err.Error(), "remote error: tls:") {
		return err.Error()
	} else if err != nil {
		return ""
	}
	in := bufio.NewReader(c)
	for _, path := range paths {
		req, _ := http.NewRequest("GET", "https://"+host+path, nil)
		if req.Write(c) != nil {
			return ""
		}
		resp, err := http.ReadResponse(in, req)
		if err != nil {
			return ""
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusMisdirectedRequest {
			return "421 for " + path
		}
	}
	return ""
}

func TestOpenIsNeverRefusedByARealTraefik(t *testing.T) {
	images := strings.Fields(os.Getenv("TM_REAL_TRAEFIK"))
	if len(images) == 0 {
		t.Skip("TM_REAL_TRAEFIK names no image")
	}
	seed, _ := strconv.ParseInt(os.Getenv("TM_REAL_SEED"), 10, 64)
	for _, image := range images {
		t.Run(image, func(t *testing.T) {
			r := rand.New(rand.NewSource(seed + 1))
			ours, others := map[string]any{}, map[string]any{}
			tcp, static := map[string]any{}, []string{}
			about := map[string][]string{}
			for i := range scenarios {
				point := fmt.Sprintf("e%d", i)
				static = append(static, fmt.Sprintf("--entrypoints.%s.address=:%d", point, 20000+i))
				if r.Intn(6) == 0 {
					static = append(static, "--entrypoints."+point+".http.tls=true")
					if r.Intn(2) == 0 {
						static = append(static, "--entrypoints."+point+".http.tls.options="+pick(r, "tm-compatible@file", "own@file", "hard@file"))
					}
				}
				main := pick(r, "tm-compatible", "tm-compatible@file", "own")
				for n := range 1 + r.Intn(4) {
					name := fmt.Sprintf("r%d-%d", i, n)
					d := map[string]any{"rule": someRule(r, r.Intn(3)), "entryPoints": []string{point}, "service": "s"}
					if n == 0 && r.Intn(3) > 0 {
						d["rule"] = "Host(`tm.test`)" + pick(r, "", "", " && PathPrefix(`/`)", " || Host(`b.test`)")
					}
					if strings.Contains(d["rule"].(string), "{sub") {
						d["ruleSyntax"] = "v2"
					}
					if p := r.Intn(4); p > 1 {
						d["priority"] = []int{1, 9000}[p-2]
					}
					if r.Intn(8) == 0 {
						d["middlewares"] = []string{"missing"}
					}
					if r.Intn(6) > 0 {
						profile := main
						if r.Intn(4) == 0 {
							profile = pick(r, "", "default", "tm-compatible", "own", "hard", "gone")
						}
						d["tls"] = map[string]any{}
						if profile != "" {
							d["tls"] = map[string]any{"options": profile}
						}
					}
					if raw, _ := json.Marshal(d); true {
						about[point] = append(about[point], name+" "+string(raw))
					}
					if r.Intn(5) == 0 {
						others[name] = d
					} else {
						ours[name] = d
					}
				}
				if r.Intn(6) == 0 {
					d := map[string]any{"rule": pick(r, "HostSNI(`tm.test`)", "HostSNI(`*`)", "HostSNI(`b.test`)", "HostSNIRegexp(`^tm`)"), "entryPoints": []string{point}, "service": "s"}
					if k := r.Intn(4); k > 0 {
						d["tls"] = map[string]any{"passthrough": k == 1}
					}
					tcp[fmt.Sprintf("t%d", i)] = d
					raw, _ := json.Marshal(d)
					about[point] = append(about[point], "tcp "+string(raw))
				}
			}
			mine, _ := json.Marshal(map[string]any{"http": map[string]any{"routers": ours, "services": map[string]any{"s": map[string]any{"loadBalancer": map[string]any{"servers": []any{map[string]any{"url": "http://127.0.0.1:8080"}}}}}},
				"tcp": map[string]any{"routers": tcp, "services": map[string]any{"s": map[string]any{"loadBalancer": map[string]any{"servers": []any{map[string]any{"address": "127.0.0.1:1"}}}}}},
				"tls": map[string]any{"options": map[string]any{"default": map[string]any{"minVersion": "VersionTLS13", "curvePreferences": []string{"X25519MLKEM768"}}, "hard": map[string]any{"curvePreferences": []string{"X25519MLKEM768"}},
					"tm-compatible": map[string]any{"minVersion": "VersionTLS12"}, "own": map[string]any{"curvePreferences": []string{"X25519MLKEM768", "X25519"}}}}})
			rest, _ := json.Marshal(map[string]any{"http": map[string]any{"routers": others}})
			tr := startTraefik(t, image, static, map[string]string{"a.yml": string(mine), "b.yml": string(rest)})
			at := tr.address()
			live := routes.WayLive{Support: tlsnames.SupportOf("3.8.3")}
			for _, proto := range []string{"http", "tcp"} {
				if proto == "tcp" && len(tcp) == 0 {
					continue
				}
				for _, item := range fromTraefik(t, at, "/api/"+proto+"/routers") {
					live.Routers = append(live.Routers, routerOf(proto, plainMap(item)))
				}
			}
			var points []yamlrt.Map
			for _, item := range fromTraefik(t, at, "/api/entrypoints") {
				points = append(points, item.(yamlrt.Map))
			}
			live.Points = pointsOf(points)
			way := routes.NewWay(routes.WayTexts(context.Background(), [][2]string{{"a.yml", string(mine)}}), live, nil)
			open, careful, blocked := 0, 0, 0
			for i := range scenarios {
				for _, host := range []string{"tm.test", "b.test"} {
					point := fmt.Sprintf("e%d", i)
					said := way.At(host, live.Points[slices.IndexFunc(live.Points, func(e routes.EntryPoint) bool { return e.Name == point })])
					got := oldDevice(fmt.Sprintf("%s:%d", at, 20000+i), host, "/", "/x", "/api/overview", "/")
					switch {
					case said.State == routes.WayOpen && got != "":
						t.Errorf("%s on %s is called open, but: %s\n  %s", host, point, got, strings.Join(about[point], "\n  "))
					case said.State == routes.WayOpen:
						open++
					case got == "":
						careful++
					case said.State == routes.WayNone && reaches(live.Routers, host, point):
						t.Errorf("%s on %s has a route and nobody says so: %s\n  %s", host, point, got, strings.Join(about[point], "\n  "))
					default:
						blocked++
					}
				}
			}
			t.Logf("open and reached %d, not called open but reached %d, refused %d", open, careful, blocked)
			if open < 20 {
				t.Errorf("only %d open cases, the test says little", open)
			}
		})
	}
}

func reaches(live []readiness.Router, host, point string) bool {
	for _, r := range live {
		if r.TLS && !r.Down && len(r.EntryPoints) == 1 && r.EntryPoints[0] == point && readiness.ReachOf(r.Rule).May(host) {
			return true
		}
	}
	return false
}
