package pyurl

import (
	"encoding/json"
	"os"
	"testing"
)

func TestParseMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		URL       string  `json:"url"`
		Error     bool    `json:"error"`
		Scheme    string  `json:"scheme"`
		Netloc    string  `json:"netloc"`
		Hostname  *string `json:"hostname"`
		Port      *int    `json:"port"`
		PortError bool    `json:"port_error"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors {
		s, err := Parse(v.URL)
		if (err != nil) != v.Error {
			t.Errorf("%q: error %v, want error %v", v.URL, err, v.Error)
			continue
		}
		if v.Error {
			continue
		}
		if s.Scheme != v.Scheme || s.Netloc != v.Netloc {
			t.Errorf("%q: got %q %q want %q %q", v.URL, s.Scheme, s.Netloc, v.Scheme, v.Netloc)
		}
		h, ok := s.Hostname()
		if (v.Hostname == nil) == ok || (ok && h != *v.Hostname) {
			t.Errorf("%q: hostname %q %v want %v", v.URL, h, ok, v.Hostname)
		}
		p, has, perr := s.Port()
		if (perr != nil) != v.PortError || (v.Port == nil) == has || (has && p != *v.Port) {
			t.Errorf("%q: port %d %v %v want %v %v", v.URL, p, has, perr, v.Port, v.PortError)
		}
	}
}

func TestLogin(t *testing.T) {
	for in, want := range map[string]string{"http://u:p@h/x@y": "u:p", "u:p@h": "u:p", "TOKEN@h:80": "TOKEN", "http://h/x@y": "", "h:80": "", "": "", "http://[::1@h": "", "http:/u:p@h": "http:/u:p",
		"http://u:p/w@h/x": "u:p/w", "http://u:p@w:x?@h": "u:p@w:x?", "http://u:/w@h": "u:/w", "http://a@u:p/w@h": "a@u:p/w", "http://h:80/x@y": "", "//u:p#w@h": "u:p#w", "http:/\n/u:p/w@h": "u:p/w"} {
		if got := Login(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestForLogHidesEverythingBeforeTheLastAt(t *testing.T) {
	for in, want := range map[string]string{
		"http://user:12/x@host":       "http://***@host",
		"http://user:80?x@host":       "http://***@host",
		"http://us/er:pw@host":        "http://***@host",
		"http://user:80#x@host:8080/": "http://***@host:8080/",
		"HTTPS://a@b:pw@host/path":    "HTTPS://***@host/path",
		"user:pw@host":                "***@host",
		"us/er:pw@host":               "***@host",
		"secret://pw@host":            "***@host",
		"ssh://git:pw@host/r.git":     "ssh://***@host/r.git",
		"http://[bad:pw@host":         "http://***@host",
		"http://host:8080/api":        "http://host:8080/api",
		"":                            "",
	} {
		if got := ForLog(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestAPasswordWithASlashIsMasked(t *testing.T) {
	for in, want := range map[string]string{
		"http://user:pa/ss@host":         "http://***@host",
		"https://user:pa?ss@host:8443/x": "https://***@host:8443/x",
		"http://user:pa#ss@host/x":       "http://***@host/x",
		"user:pa/ss@host":                "***@host",
		"http://host:8080/x@y":           "http://host:8080/x@y",
		"http://user:hunter2@host/a@b/c": "http://***@host/a@b/c",
		"http://user:pa/ss@wo/rd@host/x": "http://***@host/x",
	} {
		if got := MaskLogin(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
