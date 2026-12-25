package pyurl

import (
	"regexp"
	"strconv"
	"strings"
)

const hidden = "***"

var (
	plainUser = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	plainPort = regexp.MustCompile(`^[0-9]{1,5}$`)
	webScheme = regexp.MustCompile(`^\s*(?i:https?|tcp|ssh|git)://`)
	scpHost   = regexp.MustCompile(`^[^/:]+:([^0-9]|$)`)
)

var lineBreaks = strings.NewReplacer("\t", "", "\r", "", "\n", "")

func maskWithoutScheme(u string) string {
	i := strings.LastIndexByte(u, '@')
	if i < 0 || plainUser.MatchString(u[:i]) && scpHost.MatchString(u[i+1:]) {
		return u
	}
	return hidden + u[i:]
}

func openLogin(u, netloc string) (string, bool) {
	host := netloc[strings.LastIndexByte(netloc, '@')+1:]
	_, port, found := strings.Cut(host[strings.LastIndexByte(host, ']')+1:], ":")
	if !found || strings.Count(u, "@") == strings.Count(netloc, "@") {
		return "", false
	}
	if n, err := strconv.Atoi(port); err == nil && plainPort.MatchString(port) && n <= 65535 {
		return "", false
	}
	_, rest, _ := strings.Cut(lineBreaks.Replace(u), "//")
	return rest[:max(0, strings.LastIndexByte(rest, '@'))], true
}

func Login(u string) string {
	p, err := Parse(u)
	if err != nil {
		return ""
	}
	if login, open := openLogin(u, p.Netloc); open {
		return login
	}
	from := p.Netloc
	if from == "" {
		from = u
	}
	if i := strings.LastIndexByte(from, '@'); i >= 0 {
		return from[:i]
	}
	return ""
}

func OpenLogin(u string) bool {
	p, err := Parse(u)
	if err != nil {
		return false
	}
	_, open := openLogin(u, p.Netloc)
	return open
}

func MaskLogin(u string) string {
	p, err := Parse(u)
	switch {
	case u == "":
		return ""
	case err != nil:
		return hidden
	case p.Netloc == "":
		return maskWithoutScheme(u)
	}
	if _, open := openLogin(u, p.Netloc); open {
		scheme := ""
		if p.Scheme != "" {
			scheme = p.Scheme + ":"
		}
		return scheme + "//" + hidden + u[strings.LastIndexByte(u, '@'):]
	}
	i := strings.LastIndexByte(p.Netloc, '@')
	if i < 0 || (p.Scheme == "ssh" || p.Scheme == "git") && !strings.Contains(p.Netloc[:i], ":") {
		return u
	}
	p.Netloc = hidden + p.Netloc[i:]
	return Unsplit(p)
}

func ForLog(u string) string {
	i := strings.LastIndexByte(u, '@')
	if i < 0 {
		return MaskLogin(u)
	}
	return strings.TrimSpace(webScheme.FindString(u)) + hidden + u[i:]
}
