package agentrole

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func listen(t *testing.T, a *inside, watch ...func(net.Conn, http.ConnState)) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := a.server()
	var open sync.WaitGroup
	srv.ConnState = func(c net.Conn, s http.ConnState) {
		for _, f := range watch {
			f(c, s)
		}
		switch s {
		case http.StateNew:
			open.Add(1)
		case http.StateClosed:
			open.Done()
		}
	}
	served := make(chan struct{})
	go func() { defer close(served); srv.Serve(ln) }()
	t.Cleanup(func() {
		srv.Close()
		<-served
		open.Wait()
	})
	return ln.Addr().String()
}

func silent(t *testing.T, address, path string) net.Conn {
	t.Helper()
	c, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	c.(*net.TCPConn).SetReadBuffer(4096)
	fmt.Fprintf(c, "GET %s HTTP/1.1\r\nHost: x\r\nX-Api-Key: %s\r\n\r\n", path, mainKey)
	if line, err := bufio.NewReaderSize(c, 16).Peek(12); err != nil || string(line) != "HTTP/1.1 200" {
		t.Fatalf("%q %v", line, err)
	}
	return c
}

func bigFolder(t *testing.T) (dir string, size int) {
	dir = t.TempDir()
	files := map[string]string{"traefik.yml": "experimental:\n  plugins:\n    p:\n      moduleName: " + strings.Repeat("m", 2<<20) + "\n"}
	for i := range 6 {
		files[fmt.Sprintf("config/%d.yml", i)] = "#" + strings.Repeat("x", 5<<20) + "\n"
		size += 5 << 20
	}
	files["config/r.yml"] = keptRoute
	lay(t, dir, files)
	return dir, size
}

func TestAnAnswerNobodyReadsBlocksNoFiles(t *testing.T) {
	dir, _ := bigFolder(t)
	a := within(t, dir, "STATIC_CONFIG_PATH="+filepath.Join(dir, "traefik.yml"))
	address := listen(t, a)
	for _, path := range []string{"/api/configs", "/api/static", "/api/traefik/plugins"} {
		silent(t, address, path)
		done := make(chan int, 1)
		go func() { done <- a.saveConfig("new.yml", "a: 1\n").Code }()
		select {
		case code := <-done:
			if code != 200 {
				t.Errorf("%s: %d", path, code)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s holds the files while nobody reads the answer", path)
		}
	}
}

func TestAnAnswerNobodyReadsEnds(t *testing.T) {
	dir, _ := bigFolder(t)
	a := within(t, dir)
	a.writeTime = 300 * time.Millisecond
	closed := make(chan struct{}, 1)
	silent(t, listen(t, a, func(_ net.Conn, s http.ConnState) {
		if s == http.StateClosed {
			closed <- struct{}{}
		}
	}), "/api/configs")
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Error("the answer waits for a caller that does not read")
	}
}

func TestSlowAnswersAndLateRequestsAreKept(t *testing.T) {
	dir, size := bigFolder(t)
	a := within(t, dir)
	a.writeTime = 700 * time.Millisecond
	address := listen(t, a)
	client := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}}
	ask := func(path string) *http.Response {
		req, _ := http.NewRequest("GET", "http://"+address+path, nil)
		req.Header.Set("X-Api-Key", mainKey)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return resp
	}
	begin := time.Now()
	resp := ask("/api/configs")
	var l listing
	var all bytes.Buffer
	var err error
	for err == nil {
		time.Sleep(60 * time.Millisecond)
		_, err = io.CopyN(&all, resp.Body, 1<<20)
	}
	resp.Body.Close()
	if err := json.Unmarshal(all.Bytes(), &l); err != nil || len(l.Files) != 7 || len(l.Files[0].Content) < size/6 {
		t.Fatalf("%d files, %v", len(l.Files), err)
	}
	if took := time.Since(begin); took < 2*a.writeTime {
		t.Fatalf("too fast to say anything: %v", took)
	}
	for range 2 {
		resp := ask("/api/events")
		if b, err := io.ReadAll(resp.Body); err != nil || resp.StatusCode != 200 || !strings.Contains(string(b), "latest") {
			t.Errorf("%d %q %v", resp.StatusCode, b, err)
		}
		resp.Body.Close()
		time.Sleep(2 * a.writeTime)
	}
	client.Transport.(*http.Transport).ExpectContinueTimeout = 10 * time.Second
	req, _ := http.NewRequest("POST", "http://"+address+"/api/configs", strings.NewReader(body("name", "new.yml", "content", "a: 1\n")))
	req.Header.Set("X-Api-Key", mainKey)
	req.Header.Set("Expect", "100-continue")
	late, err := client.Do(req)
	if err != nil || late.StatusCode != 200 {
		t.Fatalf("a body the agent has to ask for: %v %v", late, err)
	}
	late.Body.Close()
}
