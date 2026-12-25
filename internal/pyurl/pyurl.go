package pyurl

import (
	"errors"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

var ErrInvalid = errors.New("invalid URL")

type Split struct {
	Scheme   string
	Netloc   string
	Path     string
	Query    string
	Fragment string
}

const schemeChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+-."

func isC0OrSpace(r rune) bool { return r <= ' ' }

func Parse(url string) (Split, error) {
	url = strings.TrimLeftFunc(url, isC0OrSpace)
	url = strings.NewReplacer("\t", "", "\r", "", "\n", "").Replace(url)
	var s Split
	if i := strings.IndexByte(url, ':'); i > 0 && isASCIILetter(url[0]) {
		ok := true
		for _, r := range url[:i] {
			if !strings.ContainsRune(schemeChars, r) {
				ok = false
				break
			}
		}
		if ok {
			s.Scheme, url = strings.ToLower(url[:i]), url[i+1:]
		}
	}
	hasNetloc := false
	if strings.HasPrefix(url, "//") {
		hasNetloc = true
		end := len(url)
		for _, c := range "/?#" {
			if j := strings.IndexRune(url[2:], c); j >= 0 && j+2 < end {
				end = j + 2
			}
		}
		s.Netloc, url = url[2:end], url[end:]
		open, closed := strings.Contains(s.Netloc, "["), strings.Contains(s.Netloc, "]")
		if open != closed {
			return Split{}, ErrInvalid
		}
		if open && closed {
			if err := checkBracketedNetloc(s.Netloc); err != nil {
				return Split{}, err
			}
		}
	}
	if i := strings.IndexByte(url, '#'); i >= 0 {
		url, s.Fragment = url[:i], url[i+1:]
	}
	if i := strings.IndexByte(url, '?'); i >= 0 {
		url, s.Query = url[:i], url[i+1:]
	}
	s.Path = url
	if hasNetloc {
		if err := checkNetloc(s.Netloc); err != nil {
			return Split{}, err
		}
	}
	return s, nil
}

func isASCIILetter(b byte) bool { return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' }

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func checkNetloc(netloc string) error {
	if netloc == "" || isASCII(netloc) {
		return nil
	}
	n := strings.NewReplacer("@", "", ":", "", "#", "", "?", "").Replace(netloc)
	n2 := norm.NFKC.String(n)
	if n == n2 {
		return nil
	}
	if strings.ContainsAny(n2, "/?#@:") {
		return ErrInvalid
	}
	return nil
}

var ipvFuture = regexp.MustCompile(`\A[vV][a-fA-F0-9]+\..+\z`)

func checkBracketedNetloc(netloc string) error {
	hostPort := netloc[strings.LastIndex(netloc, "@")+1:]
	var host string
	if before, bracketed, found := strings.Cut(hostPort, "["); found {
		if before != "" {
			return ErrInvalid
		}
		h, port, _ := strings.Cut(bracketed, "]")
		if port != "" && !strings.HasPrefix(port, ":") {
			return ErrInvalid
		}
		host = h
	} else {
		host, _, _ = strings.Cut(hostPort, ":")
	}
	if strings.HasPrefix(host, "v") || strings.HasPrefix(host, "V") {
		if !ipvFuture.MatchString(host) {
			return ErrInvalid
		}
		return nil
	}
	addr, err := parsePyIP(host)
	if err != nil || addr.Is4() {
		return ErrInvalid
	}
	return nil
}

func parsePyIP(s string) (netip.Addr, error) {
	base, zone, hasZone := strings.Cut(s, "%")
	if hasZone {
		if zone == "" || !strings.Contains(base, ":") {
			return netip.Addr{}, ErrInvalid
		}
	}
	return netip.ParseAddr(s)
}

func (s Split) hostinfo() (string, string, bool) {
	hostinfo := s.Netloc[strings.LastIndex(s.Netloc, "@")+1:]
	var host, port string
	if _, bracketed, found := strings.Cut(hostinfo, "["); found {
		h, rest, _ := strings.Cut(bracketed, "]")
		_, port, _ = strings.Cut(rest, ":")
		host = h
	} else {
		host, port, _ = strings.Cut(hostinfo, ":")
	}
	return host, port, port != ""
}

func (s Split) Hostname() (string, bool) {
	host, _, _ := s.hostinfo()
	if host == "" {
		return "", false
	}
	name, zone, hasZone := strings.Cut(host, "%")
	out := PyLower(name)
	if hasZone {
		out += "%" + zone
	}
	return out, true
}

func (s Split) Port() (int, bool, error) {
	_, port, ok := s.hostinfo()
	if !ok {
		return 0, false, nil
	}
	if !isASCII(port) {
		return 0, false, ErrInvalid
	}
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return 0, false, ErrInvalid
		}
	}
	n, err := strconv.Atoi(port)
	if err != nil || n > 65535 {
		return 0, false, ErrInvalid
	}
	return n, true, nil
}

func PyLower(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "İ", "i̇"))
}

var usesNetloc = map[string]bool{"": true, "ftp": true, "http": true, "gopher": true, "nntp": true, "telnet": true,
	"imap": true, "wais": true, "file": true, "mms": true, "https": true, "shttp": true, "snews": true,
	"prospero": true, "rtsp": true, "rtsps": true, "rtspu": true, "rsync": true, "svn": true, "svn+ssh": true,
	"sftp": true, "nfs": true, "git": true, "git+ssh": true, "ws": true, "wss": true, "itms-services": true}

func Unsplit(s Split) string {
	url := s.Path
	if s.Netloc != "" || s.Scheme != "" && usesNetloc[s.Scheme] || strings.HasPrefix(url, "//") {
		if url != "" && url[0] != '/' {
			url = "/" + url
		}
		url = "//" + s.Netloc + url
	}
	if s.Scheme != "" {
		url = s.Scheme + ":" + url
	}
	if s.Query != "" {
		url += "?" + s.Query
	}
	if s.Fragment != "" {
		url += "#" + s.Fragment
	}
	return url
}
