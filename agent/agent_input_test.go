package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSafeBaseName(t *testing.T) {
	for _, name := range []string{"dynamic.yml", "my routes.yaml", "app-1.yml", "a.b.yml"} {
		if _, ok := safeBaseName(name); !ok {
			t.Fatalf("%q should be accepted", name)
		}
	}
	for _, name := range []string{"", ".", "..", "../x", "a/b", "a\\b", "x\x00y", "..hidden", "a..b.yml"} {
		if _, ok := safeBaseName(name); ok {
			t.Fatalf("%q should be refused", name)
		}
	}
}

func TestCreateFileBakRejectsUnsafeNames(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dynamic.yml")
	if err := os.WriteFile(target, []byte("http: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: &Config{BackupDir: root}}
	for _, name := range []string{"../escape", "a/b", "..", ".", "a\\b", "x\x00y"} {
		if err := a.createFileBak(target, name); err == nil {
			t.Fatalf("%q was accepted as a backup name", name)
		}
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".bak") {
			t.Fatalf("a backup landed outside the backup folder: %s", e.Name())
		}
	}
}

func TestCreateFileBakEmptyNameUsesTheTargetName(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dynamic.yml")
	if err := os.WriteFile(target, []byte("http: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: &Config{BackupDir: root}}
	if err := a.createFileBak(target, ""); err != nil {
		t.Fatal(err)
	}
	if found, _ := filepath.Glob(filepath.Join(a.backupDir(), "dynamic.yml.*.bak")); len(found) != 1 {
		t.Fatalf("expected one backup named after the file, found %v", found)
	}
}

func TestSingleFileConfigWriteNamesTheBackupAfterTheFile(t *testing.T) {
	root := t.TempDir()
	cfg := filepath.Join(root, "dynamic.yml")
	if err := os.WriteFile(cfg, []byte("http: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := &App{cfg: &Config{ConfigPath: cfg, BackupDir: root}}
	if w := postConfig(a, "../../escape", "http:\n  routers: {}\n"); w.Code != http.StatusConflict {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	if w := postConfig(a, "dynamic.yml", "http:\n  routers: {}\n"); w.Code != http.StatusOK {
		t.Fatalf("got %d: %s", w.Code, w.Body.String())
	}
	if found, _ := filepath.Glob(filepath.Join(a.backupDir(), "dynamic.yml.*.bak")); len(found) != 1 {
		t.Fatalf("the backup was not named after the config file: %v", found)
	}
	if escaped, _ := filepath.Glob(filepath.Join(filepath.Dir(root), "escape*")); len(escaped) > 0 {
		t.Fatalf("a client-supplied name wrote outside the backup folder: %v", escaped)
	}
}

func logsApp(t *testing.T, lines int) *App {
	t.Helper()
	path := filepath.Join(t.TempDir(), "access.log")
	var b strings.Builder
	for i := 0; i < lines; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return &App{cfg: &Config{AccessLogPath: path}}
}

func getLogs(a *App, query string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	a.logsHandler(w, httptest.NewRequest(http.MethodGet, "/api/traefik/logs"+query, nil))
	return w
}

func logLines(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	var out struct {
		Lines []string `json:"lines"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("bad json: %v (%s)", err, w.Body.String())
	}
	return out.Lines
}

func TestLogsRejectsInvalidLines(t *testing.T) {
	a := logsApp(t, 10)
	for _, q := range []string{"?lines=-1", "?lines=0", "?lines=abc", "?lines=5abc", "?lines="} {
		w := getLogs(a, q)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Invalid lines parameter") {
			t.Fatalf("%s: got %d %s", q, w.Code, w.Body.String())
		}
	}
}

func TestLogsDefaultsTo100(t *testing.T) {
	if n := len(logLines(t, getLogs(logsApp(t, 150), ""))); n != 100 {
		t.Fatalf("got %d lines", n)
	}
}

func TestLogsCapsAt50000(t *testing.T) {
	if n := len(logLines(t, getLogs(logsApp(t, 50200), "?lines=99999"))); n != 50000 {
		t.Fatalf("got %d lines", n)
	}
}

func TestLogsAllowsMoreThan1000(t *testing.T) {
	if n := len(logLines(t, getLogs(logsApp(t, 6000), "?lines=5000"))); n != 5000 {
		t.Fatalf("got %d lines", n)
	}
}

func TestLogsStopsAtTheByteCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	line := strings.Repeat("x", 1<<20)
	var b strings.Builder
	for i := 0; i < 25; i++ {
		b.WriteString(line)
		b.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	w := getLogs(&App{cfg: &Config{AccessLogPath: path}}, "?lines=100")
	if n := len(logLines(t, w)); n != logMaxBytes/(1<<20) {
		t.Fatalf("got %d lines", n)
	}
	if w.Body.Len() > logMaxBytes+(1<<16) {
		t.Fatalf("response is %d bytes", w.Body.Len())
	}
}

func TestLogsEncodedSizeStaysWithinTheCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	line := bytes.Repeat([]byte{0xff}, 1000)
	var b bytes.Buffer
	for i := 0; i < 25000; i++ {
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	w := getLogs(&App{cfg: &Config{AccessLogPath: path}}, "?lines=50000")
	lines := logLines(t, w)
	if len(lines) == 0 || len(lines) != logMaxBytes/3000 {
		t.Fatalf("got %d lines", len(lines))
	}
	if w.Body.Len() > logMaxBytes+3*logMaxLines+(1<<16) {
		t.Fatalf("response is %d bytes", w.Body.Len())
	}
}

func TestLogsHTMLCharactersCountAsEscaped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	line := strings.Repeat("<>&", 1000)
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		b.WriteString(line)
		b.WriteString("\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	w := getLogs(&App{cfg: &Config{AccessLogPath: path}}, "?lines=50000")
	if n := len(logLines(t, w)); n != logMaxBytes/18000 {
		t.Fatalf("got %d lines", n)
	}
	if w.Body.Len() > logMaxBytes+3*logMaxLines+(1<<16) {
		t.Fatalf("response is %d bytes", w.Body.Len())
	}
}

func TestLogsASCIILinesKeepTheirCount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "access.log")
	var b strings.Builder
	for i := 0; i < 60000; i++ {
		fmt.Fprintf(&b, "%05d %s\n", i, strings.Repeat("a", 300))
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	lines := logLines(t, getLogs(&App{cfg: &Config{AccessLogPath: path}}, "?lines=50000"))
	if len(lines) != 50000 || !strings.HasPrefix(lines[0], "10000 ") || !strings.HasPrefix(lines[49999], "59999 ") {
		t.Fatalf("got %d lines", len(lines))
	}
}

func TestJSONStringCostMatchesTheEncoder(t *testing.T) {
	cases := []string{
		"", "plain", "\"q\" \\ /", "<a href=x>&amp;</a>", "\b\f\n\r\t\x00\x01\x1f\x7f",
		"caf\u00e9 \u4e2d \U0001F600", "\u2028\u2029", "\xff\xfe bad \xc3", "\xe2\x82", "\xed\xa0\x80",
		string(bytes.Repeat([]byte{0xff}, 1000)),
	}
	all := make([]byte, 256)
	for i := range all {
		all[i] = byte(i)
	}
	cases = append(cases, string(all))
	for _, s := range cases {
		s = validLogLine(s)
		var buf bytes.Buffer
		if err := json.NewEncoder(&buf).Encode(s); err != nil {
			t.Fatal(err)
		}
		if want := buf.Len() - 3; jsonStringCost(s) != want {
			t.Fatalf("%q: cost %d want %d", s, jsonStringCost(s), want)
		}
	}
}

func TestValidLogLineReplacesEachInvalidByte(t *testing.T) {
	if got := validLogLine("a\xff\xfeb\xc3"); got != "a\uFFFD\uFFFDb\uFFFD" {
		t.Fatalf("got %q", got)
	}
	if got := validLogLine("caf\u00e9"); got != "caf\u00e9" {
		t.Fatalf("got %q", got)
	}
}

func TestLogsOneHugeLineIsNotBuffered(t *testing.T) {
	data := []byte("small\n" + strings.Repeat("y", 3000))
	got := tailLogLines(bytes.NewReader(data), int64(len(data)), 10, 1000)
	if len(got) != 0 {
		t.Fatalf("got %q", got)
	}
}

func referenceTail(data []byte, limit int) []string {
	var all []string
	for _, part := range strings.Split(string(data), "\n") {
		if line := strings.TrimSpace(part); line != "" {
			all = append(all, line)
		}
	}
	if len(all) > limit {
		all = all[len(all)-limit:]
	}
	return all
}

func TestTailMatchesAFullRead(t *testing.T) {
	cases := map[string]string{
		"empty":            "",
		"only newlines":    "\n\n\n",
		"one line":         "one",
		"no trailing":      "a\nb\nc",
		"trailing":         "a\nb\nc\n",
		"blank lines":      "a\n\n  \nb\n\n\nc\n\n",
		"crlf":             "a\r\nb\r\n\r\nc\r\n",
		"leading space":    "  a  \n\tb\t\n",
		"long and short":   strings.Repeat("z", 50) + "\nq\n" + strings.Repeat("w", 23) + "\n",
		"first line kept":  "first\nsecond\nthird\n",
		"many short lines": strings.Repeat("ab\n", 200),
	}
	saved := logReadChunk
	defer func() { logReadChunk = saved }()
	for _, chunk := range []int{1, 2, 3, 7, 64, 65536} {
		logReadChunk = chunk
		for name, body := range cases {
			for _, limit := range []int{1, 2, 3, 5, 1000} {
				data := []byte(body)
				got := tailLogLines(bytes.NewReader(data), int64(len(data)), limit, logMaxBytes)
				want := referenceTail(data, limit)
				if len(want) == 0 {
					want = []string{}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("%s chunk=%d limit=%d: got %q want %q", name, chunk, limit, got, want)
				}
			}
		}
	}
}
