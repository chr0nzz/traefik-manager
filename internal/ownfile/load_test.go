package ownfile

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

type loadCase struct {
	text string
	want *string
}

func loadCases(t testing.TB) []loadCase {
	f, err := os.Open(filepath.Join("testdata", "load.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var raw [][]*string
	if err := json.NewDecoder(zr).Decode(&raw); err != nil {
		t.Fatal(err)
	}
	out := make([]loadCase, len(raw))
	for i, c := range raw {
		out[i] = loadCase{*c[0], c[1]}
	}
	return out
}

func TestReadsEveryFormV1Reads(t *testing.T) {
	bad, accepted, unread := 0, 0, 0
	for _, c := range loadCases(t) {
		doc, err := parseText(c.text)
		if c.want == nil {
			unread++
			if err == nil {
				accepted++
			}
			continue
		}
		got := ""
		if err == nil {
			b, merr := Marshal(doc.Value)
			got, err = string(b), merr
		}
		if err != nil || got != *c.want {
			if bad++; bad <= 40 {
				t.Errorf("%.300q:\n got %.300q %v\nwant %.300q", c.text, got, err, *c.want)
			}
		}
	}
	if unread != 21418 || accepted != 1137 {
		t.Errorf("Go reads %d of the %d texts v1 refuses, reviewed were 1137 of 21418", accepted, unread)
	}
	if bad > 0 {
		t.Errorf("%d differ from v1", bad)
	}
}

func TestTheStrictReaderAcceptsExactlyWhatV1Accepts(t *testing.T) {
	bad := 0
	for _, c := range loadCases(t) {
		doc, err := parseText(c.text)
		if err == nil {
			err = doc.Refused
		}
		if (err == nil) != (c.want != nil) {
			if bad++; bad <= 40 {
				t.Errorf("%.200q: %v, v1 reads it %v", c.text, err, c.want != nil)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d differ from v1", bad)
	}
}
