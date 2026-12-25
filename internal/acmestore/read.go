package acmestore

import (
	"encoding/pem"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"crypto/x509"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/settings"
)

const (
	MaxStoreBytes = 32 << 20
	maxCertBytes  = 1 << 20
)

var certKeys = []string{"Certificates", "certificates"}

func Files(configured string, warn *log.Logger) []string {
	var out []string
	add := func(p string) {
		for _, have := range out {
			if have == p {
				return
			}
		}
		out = append(out, p)
	}
	for _, part := range strings.Split(configured, ",") {
		if part = settings.PyStrip(part); part == "" {
			continue
		}
		if st, err := os.Stat(part); err != nil || !st.IsDir() {
			add(part)
			continue
		}
		entries, err := os.ReadDir(part)
		if err != nil {
			if warn != nil {
				warn.Printf("Could not list acme directory %s: %s", settings.PyRepr(part), osText(err))
			}
			continue
		}
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			full := strings.TrimSuffix(part, "/") + "/" + e.Name()
			if IsFile(full) {
				add(full)
			}
		}
	}
	return out
}

func IsFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func Writable(path string) bool {
	return path != "" && IsFile(path) && syscall.Access(path, 0x2) == nil
}

func TooLarge(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Size() > MaxStoreBytes
}

type Listing struct {
	Certs  []map[string]any
	Errors []string
	Found  bool
}

func List(files []string, resolve func(string) string, errl *log.Logger) *Listing {
	out := &Listing{}
	for _, configured := range files {
		path := resolve(configured)
		if path == "" || !Exists(path) {
			out.Errors = append(out.Errors, "acme.json not found at "+configured+".")
			continue
		}
		out.Found = true
		problem := out.add(path)
		if problem == "" {
			continue
		}
		if !strings.HasPrefix(problem, "Permission denied reading ") {
			errl.Printf("Error reading acme.json")
			problem = filepath.Base(path) + ": " + problem
		}
		out.Errors = append(out.Errors, problem)
	}
	return out
}

func (l *Listing) add(path string) string {
	raw, err := fileio.ReadRegular(path, MaxStoreBytes)
	switch {
	case errors.Is(err, fileio.ErrTooLarge):
		return "it is too large to be shown"
	case errors.Is(err, fs.ErrPermission):
		return "Permission denied reading " + path + ". Run Traefik Manager as the user that owns it, do not chmod it."
	case errors.Is(err, fileio.ErrNotRegular):
		return "it is not a regular file"
	case err != nil:
		return osText(err)
	}
	if !utf8.Valid(raw) {
		return "the file is not UTF-8 text"
	}
	text := strings.ReplaceAll(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\r", "\n")
	if text = settings.PyStrip(text); text == "" {
		return ""
	}
	data, err := parseJSON(text)
	if err != nil {
		return err.Error()
	}
	store, isMap := data.(*Object)
	if !isMap {
		return noAttribute(data, "items")
	}
	for _, resolver := range store.keys {
		block, isMap := store.vals[resolver].(*Object)
		if !isMap {
			continue
		}
		if problem := l.addResolver(resolver, block, filepath.Base(path)); problem != "" {
			return problem
		}
	}
	return ""
}

func (l *Listing) addResolver(resolver string, block *Object, source string) string {
	var list any = []any{}
	for _, k := range certKeys {
		if v, _ := block.Get(k); truthy(v) {
			list = v
			break
		}
	}
	items, isList := list.([]any)
	if !isList {
		switch list.(type) {
		case string, *Object:
			return noAttribute("", "get")
		}
		return "'" + typeName(list) + "' object is not iterable"
	}
	for _, item := range items {
		cert, isMap := item.(*Object)
		if !isMap {
			return noAttribute(item, "get")
		}
		domain, has := cert.Get("domain")
		if !has {
			domain = newObject()
		}
		pem, has := cert.Get("certificate")
		if !has {
			pem = ""
		}
		names, isMap := domain.(*Object)
		if !isMap {
			return noAttribute(domain, "get")
		}
		main, has := names.Get("main")
		if !has {
			main = ""
		}
		sans, _ := names.Get("sans")
		if !truthy(sans) {
			sans = []any{}
		}
		notAfter, _ := storedExpiry(pem)
		l.Certs = append(l.Certs, map[string]any{"resolver": plain(resolver), "main": plain(main), "sans": plain(sans), "not_after": notAfter, "source": source})
	}
	return ""
}

func noAttribute(v any, attr string) string {
	return "'" + typeName(v) + "' object has no attribute '" + attr + "'"
}

func typeName(v any) string {
	switch x := v.(type) {
	case nil:
		return "NoneType"
	case bool:
		return "bool"
	case string:
		return "str"
	case number:
		if x.isFloat() {
			return "float"
		}
		return "int"
	case []any:
		return "list"
	}
	return "dict"
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case number:
		return strings.Trim(x.text(), "-0.") != ""
	case []any:
		return len(x) > 0
	case *Object:
		return len(x.keys) > 0
	}
	return true
}

func decodeBase64(s string) ([]byte, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return nil, false
		}
	}
	out := make([]byte, 0, len(s)/4*3)
	quad, pads := 0, 0
	left := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		var v byte
		switch {
		case c == '=':
			if pads++; quad >= 2 && quad+pads >= 4 {
				return out, true
			}
			continue
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+':
			v = 62
		case c == '/':
			v = 63
		default:
			continue
		}
		pads = 0
		switch quad {
		case 0:
			left = v
		case 1:
			out = append(out, left<<2|v>>4)
			left = v & 0x0f
		case 2:
			out = append(out, left<<4|v>>2)
			left = v & 0x03
		case 3:
			out = append(out, left<<6|v)
			left = 0
		}
		quad = (quad + 1) % 4
	}
	return out, quad == 0
}

func storedExpiry(v any) (until any, readable bool) {
	s, isText := v.(string)
	if !isText {
		return nil, true
	}
	raw, ok := decodeBase64(s)
	if !ok {
		return nil, true
	}
	cert, ok := firstCertificate(raw)
	return expiry(cert), ok
}

func expiry(cert *x509.Certificate) any {
	if cert == nil {
		return nil
	}
	return cert.NotAfter.UTC().Format("2006-01-02T15:04:05Z")
}

func firstCertificate(raw []byte) (*x509.Certificate, bool) {
	for rest := raw; ; {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			text := string(raw)
			return nil, !strings.Contains(text, "-----BEGIN CERTIFICATE") && !strings.Contains(text, "-----BEGIN X509 CERTIFICATE")
		}
		if block.Type == "CERTIFICATE" || block.Type == "X509 CERTIFICATE" {
			cert, err := x509.ParseCertificate(block.Bytes)
			return cert, err == nil
		}
	}
}

var commonName = []int{2, 5, 4, 3}

func FileCert(path string) (map[string]any, bool) {
	raw, err := fileio.ReadRegular(path, maxCertBytes)
	if err != nil {
		return nil, true
	}
	cert, ok := firstCertificate(raw)
	if !ok {
		return nil, false
	}
	main, sans := path[strings.LastIndexByte(path, '/')+1:], []any{}
	if cert != nil {
		for i := len(cert.Subject.Names) - 1; i >= 0; i-- {
			if n := cert.Subject.Names[i]; n.Type.Equal(commonName) {
				text, isText := n.Value.(string)
				if !isText {
					return nil, false
				}
				main = text
			}
		}
		for i, name := range cert.DNSNames {
			if i == 0 {
				main = name
			}
			sans = append(sans, name)
		}
	}
	return map[string]any{"resolver": "file", "main": main, "sans": sans, "not_after": expiry(cert), "certFile": path}, true
}

type Expiry struct{ Resolver, Main, NotAfter string }

func Expiries(path string) (found []Expiry, complete bool) {
	raw, err := fileio.ReadRegular(path, MaxStoreBytes)
	if err != nil {
		return nil, false
	}
	text := settings.PyStrip(strings.ToValidUTF8(string(raw), "\ufffd"))
	if text == "" {
		return nil, true
	}
	data, err := parseJSON(text)
	store, isMap := data.(*Object)
	if err != nil || !isMap {
		return nil, false
	}
	complete = true
	for _, resolver := range store.keys {
		block, isMap := store.vals[resolver].(*Object)
		if !isMap {
			continue
		}
		var items []any
		for _, k := range certKeys {
			if v, _ := block.Get(k); truthy(v) {
				items, _ = v.([]any)
				break
			}
		}
		for _, item := range items {
			cert, isMap := item.(*Object)
			if !isMap {
				continue
			}
			domain, _ := cert.Get("domain")
			names, _ := domain.(*Object)
			if names == nil {
				continue
			}
			name, _ := names.Get("main")
			main, _ := name.(string)
			stored, _ := cert.Get("certificate")
			at, ok := storedExpiry(stored)
			if !ok {
				complete = false
				continue
			}
			until, _ := at.(string)
			found = append(found, Expiry{resolver, main, until})
		}
	}
	return found, complete
}
