package main

import (
	"encoding/hex"
	"regexp"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

var (
	templateHideRe = regexp.MustCompile(`\{\{[^}]*\}\}|__TM_TPL_[0-9a-f]+__`)
	templateShowRe = regexp.MustCompile(`__TM_TPL_([0-9a-f]+)__`)
)

func hideTemplates(raw []byte) []byte {
	return templateHideRe.ReplaceAllFunc(raw, func(m []byte) []byte {
		return []byte("__TM_TPL_" + hex.EncodeToString(m) + "__")
	})
}

func showTemplates(text []byte) []byte {
	return templateShowRe.ReplaceAllFunc(text, func(m []byte) []byte {
		decoded, err := hex.DecodeString(string(m[len("__TM_TPL_") : len(m)-2]))
		if err != nil || !utf8.Valid(decoded) {
			return m
		}
		return decoded
	})
}

func unmarshalConfig(data []byte, out any) error {
	return yaml.Unmarshal(hideTemplates(data), out)
}

func marshalConfig(v any) ([]byte, error) {
	out, err := yaml.Marshal(v)
	if err != nil {
		return nil, err
	}
	return showTemplates(out), nil
}
