package agentcorpus

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

func V1Version(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "contract", "agent-v1", "main.go"))
	if err != nil {
		return "", err
	}
	m := regexp.MustCompile(`(?m)^const Version = "([^"]+)"`).FindSubmatch(b)
	if m == nil {
		return "", errors.New("the frozen agent has no version")
	}
	return string(m[1]), nil
}

func RunAll(a Agent, cases []*Case, jobs int) (map[string]*Record, []error) {
	out := map[string]*Record{}
	var errs []error
	var mu sync.Mutex
	var wg sync.WaitGroup
	slots := make(chan struct{}, max(jobs, 1))
	for _, c := range cases {
		wg.Add(1)
		slots <- struct{}{}
		go func() {
			defer func() { <-slots; wg.Done() }()
			r, err := Run(a, c)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			out[c.ID()] = r.Record
		}()
	}
	wg.Wait()
	return out, errs
}

func Files(records map[string]*Record) map[string][]byte {
	byArea := map[string]map[string]*Record{}
	for _, area := range Areas() {
		byArea[area] = map[string]*Record{}
	}
	for id, r := range records {
		area, name, _ := strings.Cut(id, "/")
		byArea[area][name] = r
	}
	out := map[string][]byte{}
	for area, list := range byArea {
		out[area] = Render(list)
	}
	return out
}
