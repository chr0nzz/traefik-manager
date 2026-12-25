package settings

import (
	"errors"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/chr0nzz/traefik-manager/internal/fileio"
	"github.com/chr0nzz/traefik-manager/internal/ownfile"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

var (
	errNotAMap  = errors.New("it is not a map of settings")
	errTooLarge = errors.New("it is larger than 16 MB")
	errNoAccess = errors.New("it cannot be opened as a file")
)

func ReadFile(path string) (blob []byte, missing bool, err error) {
	blob, err = fileio.ReadRegular(path, maxSettingsBytes)
	if err == nil {
		return blob, false, nil
	}
	if errors.Is(err, fileio.ErrTooLarge) {
		return nil, false, errTooLarge
	}
	if _, statErr := os.Lstat(path); errors.Is(err, fs.ErrNotExist) && errors.Is(statErr, fs.ErrNotExist) {
		return nil, true, nil
	}
	return nil, false, errNoAccess
}

func asSettings(v any) (yamlrt.Map, error) {
	if !truthy(v) {
		return yamlrt.Map{}, nil
	}
	if m, ok := v.(yamlrt.Map); ok {
		return m, nil
	}
	return nil, errNotAMap
}

func Document(blob []byte) (yamlrt.Map, error) {
	data, err := document(blob)
	if err != nil || !strings.HasPrefix(strings.TrimLeft(strings.TrimPrefix(string(blob), "\ufeff"), " \t\r\n"), "{") {
		return data, err
	}
	for _, it := range data {
		if strings.Contains(it.Key, `"`) {
			line := 0
			if before, _, found := strings.Cut(string(blob), it.Key); found {
				line += strings.Count(before, "\n")
			}
			return nil, &ownfile.SyntaxError{Line: line, Msg: "a quote is missing in the name of a setting"}
		}
	}
	return data, nil
}

func document(blob []byte) (yamlrt.Map, error) {
	if !utf8.Valid(blob) {
		return nil, ownfile.ErrEncoding
	}
	raw := strings.TrimPrefix(string(blob), "\ufeff")
	r := ownfile.NewV1Reader(len(raw))
	v, first := r.Parse(raw)
	if first == nil {
		return asSettings(v)
	}
	if v, err := r.Parse(docMarkers.ReplaceAllString(raw, "")); err == nil {
		return asSettings(v)
	}
	if merged, ok := allParts(r, docSplit.Split(raw, -1)); ok {
		return merged, nil
	}
	if doc, err := ownfile.Parse(blob); err == nil && (doc.Form == ownfile.Edited || doc.Form == ownfile.JSON && !doc.Duplicates) {
		return asSettings(doc.Value)
	}
	return nil, first
}

func allParts(r *ownfile.V1Reader, parts []string) (yamlrt.Map, bool) {
	merged := yamlrt.Map{}
	index := map[string]int{}
	found := false
	for _, part := range parts {
		v, err := r.Parse(pyStrip(part))
		if err != nil {
			return nil, false
		}
		if m, ok := v.(yamlrt.Map); ok {
			for _, it := range m {
				merged = setKey(merged, it.Key, it.Value, index)
			}
			found = true
		}
	}
	return merged, found
}

func Problem(data yamlrt.Map) error { return defaultsError(data) }
