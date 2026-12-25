package agentcorpus

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

const longest = 6000

type swap struct {
	find *regexp.Regexp
	with string
}

func swaps(pairs ...string) []swap {
	var out []swap
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, swap{regexp.MustCompile(pairs[i]), pairs[i+1]})
	}
	return out
}

var always = swaps(
	`"boot":"[0-9a-f]{32}"`, `"boot":"<boot>"`,
	`"at":\d{10}\b`, `"at":0`,
	`"key":"[0-9a-f]{64}"`, `"key":"<new key>"`,
	`"key_hash": ?"[0-9a-f]{64}"`, `"key_hash":"<hash>"`,
	`"id": ?"[0-9a-f]{16}"`, `"id":"<key id>"`,
	`\.tma-write-probe\.\d+`, `.tma-write-probe.<pid>`,
	`/\.?([^/\s"]+)\.tmp(-\d+|\.\d+\.\d+)\b`, `/$1.tmp-<n>`,
	`\.git-askpass-\d+\.tmp`, `.git-askpass-<n>.tmp`,
	`tma-git-test-\d+`, `tma-git-test-<n>`,
	`\.corrupt-\d{10}\b`, `.corrupt-<now>`,
	`(context deadline exceeded|net/http: request canceled)( \(Client\.Timeout exceeded while [a-z ]+\)| \(Client\.Timeout or context cancellation while reading body\))?`, `<timeout>`,
	`readLoopPeekFailLocked: `, ``,
	`(read|write) tcp [0-9.]+:\d+->[^ ]+: (read|write): (connection reset by peer|broken pipe)|\b(unexpected )?EOF\b`, `<connection lost>`,
	`dial unix docker\.sock`, `dial unix `+realSocket,
	`since=\d+s`, `since=<n>s`,
	`(Failed|Could not|Couldn't) (to )?connect to [^\n"\\]*`, `<git cannot connect>`,
	`"seconds":([1-9]|[1-5]\d|60)\b`, `"seconds":<seconds>`,
	`Try again in ([1-9]|[1-5]\d|60) s\.`, `Try again in <seconds> s.`,
)

var (
	backupTime = regexp.MustCompile(`\b20\d{6}_\d{6}\b`)
	isoTime    = regexp.MustCompile(`\b20\d\d-\d\d-\d\d[T ]\d\d:\d\d:\d\d(\.\d+)?(Z| \+0000|\+00:00)?`)
)

func recent(t time.Time) bool { return time.Since(t).Abs() < 2*time.Hour }

type steady struct {
	pairs   []string
	commits map[string]string
	backups map[string]string
	version string
}

func (s *steady) noteBackups(names []string) {
	byBase := map[string]int{}
	sort.Strings(names)
	for _, name := range names {
		at := backupTime.FindString(name)
		t, err := time.Parse("20060102_150405", at)
		if at == "" || err != nil || !recent(t) || s.backups[name] != "" {
			continue
		}
		base, rest, _ := strings.Cut(name, "."+at)
		for _, known := range s.backups {
			if strings.HasPrefix(known, base+".<time ") {
				byBase[base]++
			}
		}
		s.backups[name] = fmt.Sprintf("%s.<time %d>%s", base, byBase[base]+1, rest)
		byBase[base] = 0
	}
}

func (s *steady) text(in string) string {
	out := strings.NewReplacer(s.pairs...).Replace(in)
	for _, name := range sorted(s.backups) {
		out = strings.ReplaceAll(out, name, s.backups[name])
	}
	for sha, name := range s.commits {
		out = strings.ReplaceAll(out, sha, name)
		out = strings.ReplaceAll(out, sha[:8], name)
		out = strings.ReplaceAll(out, sha[:7], name)
	}
	for _, c := range always {
		out = c.find.ReplaceAllString(out, c.with)
	}
	out = strings.ReplaceAll(out, "traefik-manager-agent/"+s.version, "traefik-manager-agent/<version>")
	out = strings.ReplaceAll(out, `"version":"`+s.version+`"`, `"version":"<version>"`)
	out = backupTime.ReplaceAllStringFunc(out, func(m string) string {
		if t, err := time.Parse("20060102_150405", m); err == nil && recent(t) {
			return "<time>"
		}
		return m
	})
	return isoTime.ReplaceAllStringFunc(out, func(m string) string {
		if t, err := time.Parse("2006-01-02 15:04:05", strings.Replace(m[:19], "T", " ", 1)); err == nil && recent(t) {
			return "<now>"
		}
		return m
	})
}

func short(s string) string {
	if len(s) <= longest {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("<%d bytes, sha256 %x>", len(s), sum[:12])
}

var unordered = []string{"certs", "warnings", "sharedChanges"}

func order(list []any) {
	sort.SliceStable(list, func(i, j int) bool { return encode(list[i]) < encode(list[j]) })
}

func (s *steady) body(method, path, kind string, raw []byte) (any, string) {
	out := s.text(string(raw))
	if !strings.HasPrefix(kind, "application/json") {
		return nil, short(out)
	}
	quoted := strings.ReplaceAll(out, `"seconds":<seconds>`, `"seconds":"<seconds>"`)
	d := json.NewDecoder(bytes.NewReader([]byte(quoted)))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil || d.More() || v == nil {
		return nil, short(out)
	}
	path, _, _ = strings.Cut(path, "?")
	if list, ok := v.([]any); ok && method == "GET" && path == "/api/crowdsec/decisions" {
		order(list)
	}
	if m, ok := v.(map[string]any); ok {
		for _, k := range unordered {
			if list, ok := m[k].([]any); ok {
				order(list)
			}
		}
	}
	if text := encode(v); len(text) > longest {
		return nil, short(text)
	}
	return v, ""
}
