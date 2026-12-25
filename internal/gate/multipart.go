package gate

import (
	"bytes"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxMultipartParts = 1000
	maxBoundary       = 200
)

const lineBreak = `(?:\r\n|\n|\r)`

var (
	blankLine       = regexp.MustCompile(`(?:\r\n\r\n|\r\r|\n\n)`)
	oneBreak        = regexp.MustCompile(`^` + lineBreak)
	anyBreak        = regexp.MustCompile(lineBreak)
	continuedHeader = regexp.MustCompile(lineBreak + `[ \t]`)
	optionKey       = regexp.MustCompile("^([0-9A-Za-z_!#$%&'*+\\-.^`|~]+)=")
	optionToken     = regexp.MustCompile("^[0-9A-Za-z_!#$%&'*+\\-.^`|~]+")
	charsetValue    = regexp.MustCompile("^([0-9A-Za-z_!#$%&*+\\-.^`|~]*)'[0-9A-Za-z_!#$%&*+\\-.^`|~]*'([0-9A-Za-z_!#$%&'*+\\-.^`|~]+)")
	continuedOption = regexp.MustCompile(`\*[0-9]+$`)
	partCharsets    = map[string]bool{"ascii": true, "us-ascii": true, "utf-8": true, "iso-8859-1": true}
)

func decodeText(raw string, charset string) string {
	if charset != "iso-8859-1" {
		return pyReplace(raw)
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		b.WriteRune(rune(raw[i]))
	}
	return b.String()
}

func optionParts(rest string) [][2]string {
	var parts [][2]string
	for {
		if m := optionKey.FindStringSubmatch(rest); m != nil {
			key := strings.ToLower(m[1])
			rest = rest[len(m[0]):]
			if token := optionToken.FindString(rest); token != "" {
				parts = append(parts, [2]string{key, token})
			} else if strings.HasPrefix(rest, `"`) {
				for pos := 1; pos < len(rest); pos++ {
					if rest[pos] == '\\' && pos+1 < len(rest) && (rest[pos+1] == '\\' || rest[pos+1] == '"') {
						pos++
					} else if rest[pos] == '"' {
						parts = append(parts, [2]string{key, rest[:pos+1]})
						rest = rest[pos+1:]
						break
					}
				}
			}
		}
		end := strings.IndexByte(rest, ';')
		if end < 0 {
			return parts
		}
		rest = strings.TrimLeft(rest[end+1:], " \t\r\n\v\f")
	}
}

func headerOptions(value string) (string, map[string]string) {
	value, rest, _ := strings.Cut(value, ";")
	options := map[string]string{}
	continued := ""
	for _, part := range optionParts(strings.TrimSpace(rest)) {
		key, v := part[0], part[1]
		if strings.HasSuffix(key, "*") {
			key = key[:len(key)-1]
			charset := ""
			if m := charsetValue.FindStringSubmatch(v); m != nil {
				charset, v = strings.ToLower(m[1]), m[2]
			}
			if charset == "" {
				charset = continued
			}
			if partCharsets[charset] {
				continued = charset
				if raw, err := url.PathUnescape(v); err == nil {
					v = decodeText(raw, charset)
				}
			}
		}
		if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
			v = strings.NewReplacer(`\\`, `\`).Replace(v[1 : len(v)-1])
			v = strings.ReplaceAll(strings.ReplaceAll(v, `\"`, `"`), "%22", `"`)
		}
		if at := continuedOption.FindStringIndex(key); at != nil {
			options[key[:at[0]]] += v
			continue
		}
		options[key] = v
	}
	return strings.TrimSpace(value), options
}

func partHeaders(head []byte) (map[string]string, bool) {
	out := map[string]string{}
	for _, raw := range anyBreak.Split(string(continuedHeader.ReplaceAll(head, []byte(" "))), -1) {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if !utf8.ValidString(line) {
			return nil, false
		}
		name, value, _ := strings.Cut(line, ":")
		name = strings.ToLower(strings.TrimSpace(name))
		if _, twice := out[name]; !twice {
			out[name] = strings.TrimSpace(value)
		}
	}
	return out, true
}

type formError int

const (
	formRead formError = iota
	formBroken
	formTooLarge
)

func MultipartForm(h http.Header, body []byte) ([][2]string, bool) {
	fields, bad := multipartFields(h, body)
	return fields, bad == formRead
}

func multipartFields(h http.Header, body []byte) ([][2]string, formError) {
	types := h.Values("Content-Type")
	if len(types) != 1 || mimetype(types[0]) != "multipart/form-data" {
		return nil, formBroken
	}
	_, options := headerOptions(types[0])
	boundary := options["boundary"]
	if boundary == "" || len(boundary) > maxBoundary || !isASCII(boundary) {
		return nil, formBroken
	}
	end := `--` + regexp.QuoteMeta(boundary) + `(--[ \t\v\f]*` + lineBreak + `?|[ \t\v\f]*` + lineBreak + `)`
	first, err := regexp.Compile(lineBreak + `?` + end)
	if err != nil {
		return nil, formBroken
	}
	next := regexp.MustCompile(lineBreak + end)
	at := first.FindSubmatchIndex(body)
	if at == nil {
		return nil, formBroken
	}
	out := [][2]string{}
	for parts := 1; !bytes.HasPrefix(body[at[2]:at[3]], []byte("--")); parts++ {
		body = body[at[1]:]
		blank := blankLine.FindIndex(body)
		if blank == nil {
			return nil, formBroken
		}
		headers, ok := partHeaders(body[:blank[0]])
		disposition, has := headers["content-disposition"]
		if !ok || !has {
			return nil, formBroken
		}
		if parts > maxMultipartParts {
			return nil, formTooLarge
		}
		body = body[(blank[0]+blank[1])/2:]
		if at = next.FindSubmatchIndex(body); at == nil {
			return nil, formBroken
		}
		_, about := headerOptions(disposition)
		name, named := about["name"]
		if _, file := about["filename"]; file || !named {
			continue
		}
		start := oneBreak.FindIndex(body)[1]
		value := string(body[start:max(start, at[0])])
		_, typed := headerOptions(headers["content-type"])
		out = append(out, [2]string{name, decodeText(value, strings.ToLower(typed["charset"]))})
	}
	return out, formRead
}
