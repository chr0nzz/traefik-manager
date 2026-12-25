package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/chr0nzz/traefik-manager/internal/agentcorpus"
)

func main() {
	check := flag.Bool("check", false, "record again and compare with testdata, write nothing")
	only := flag.String("run", "", "only cases whose name matches this expression")
	repeat := flag.Int("repeat", 1, "with -check: this many times")
	jobs := flag.Int("j", 2*runtime.NumCPU(), "cases at the same time")
	flag.Parse()
	if err := run(*check, *only, *repeat, *jobs); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(check bool, only string, repeat, jobs int) error {
	if os.Geteuid() == 0 {
		return fmt.Errorf("run this as a normal user: root reads every file, so the cases with unreadable files would record something else")
	}
	pick, err := regexp.Compile(only)
	if err != nil {
		return err
	}
	root, err := agentcorpus.Root()
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "tm-agentcorpus-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	bin := filepath.Join(work, "agent")
	if err := agentcorpus.BuildV1(root, bin); err != nil {
		return err
	}
	version, err := agentcorpus.V1Version(root)
	if err != nil {
		return err
	}
	var cases []*agentcorpus.Case
	for _, c := range agentcorpus.Cases() {
		if pick.MatchString(c.ID()) {
			cases = append(cases, c)
		}
	}
	if !check {
		repeat = 1
	}
	bad := 0
	for round := range repeat {
		records, errs := agentcorpus.RunAll(agentcorpus.Agent{Bin: bin, Version: version}, cases, jobs)
		for _, err := range errs {
			fmt.Fprintln(os.Stderr, err)
			bad++
		}
		if !check {
			if bad > 0 {
				return fmt.Errorf("%d cases could not be recorded, nothing was written", bad)
			}
			return write(root, records, only != "")
		}
		known, err := agentcorpus.Load(root)
		if err != nil {
			return err
		}
		for _, c := range cases {
			now, was := records[c.ID()], known[c.ID()]
			switch {
			case now == nil:
			case was == nil:
				fmt.Fprintf(os.Stderr, "%s is not recorded\n", c.ID())
				bad++
			default:
				for part, d := range agentcorpus.Compare(was, now) {
					fmt.Fprintf(os.Stderr, "%s %s\n recorded: %s\n now:      %s\n", c.ID(), part, d.Was, d.Now)
					bad++
				}
			}
			delete(known, c.ID())
		}
		if only == "" {
			for name := range known {
				fmt.Fprintf(os.Stderr, "%s is recorded but not a case any more\n", name)
				bad++
			}
			if bad == 0 {
				if err := sameBytes(root, records); err != nil {
					return err
				}
			}
		}
		if bad > 0 {
			return fmt.Errorf("round %d: %d differences", round+1, bad)
		}
	}
	fmt.Printf("%d cases, %d times, equal\n", len(cases), repeat)
	return nil
}

func write(root string, records map[string]*agentcorpus.Record, some bool) error {
	if some {
		known, err := agentcorpus.Load(root)
		if err != nil {
			return err
		}
		for _, c := range agentcorpus.Cases() {
			if records[c.ID()] == nil && known[c.ID()] != nil {
				records[c.ID()] = known[c.ID()]
			}
		}
	}
	for area, b := range agentcorpus.Files(records) {
		if err := os.MkdirAll(filepath.Dir(agentcorpus.Path(root, area)), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(agentcorpus.Path(root, area), b, 0o644); err != nil {
			return err
		}
	}
	fmt.Printf("%d cases recorded\n", len(records))
	return nil
}

func sameBytes(root string, records map[string]*agentcorpus.Record) error {
	for area, b := range agentcorpus.Files(records) {
		have, err := os.ReadFile(agentcorpus.Path(root, area))
		if err != nil {
			return err
		}
		if !bytes.Equal(have, b) {
			return fmt.Errorf("testdata/%s.json has the same answers in another form, run the generator", area)
		}
	}
	return nil
}
