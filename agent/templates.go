package main

import (
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const templatePrefix = "__TM_TPL_"

var (
	templateHideRe = regexp.MustCompile(`\{\{[^}]*\}\}|__TM_TPL_`)
	templateShowRe = regexp.MustCompile(`__TM_TPL_([0-9a-f]+)__`)
	templateOnlyRe = regexp.MustCompile(`\A\{\{[^}]*\}\}\z`)
)

func hideTemplates(raw []byte) []byte {
	return templateHideRe.ReplaceAllFunc(raw, func(m []byte) []byte {
		return []byte(templatePrefix + hex.EncodeToString(m) + "__")
	})
}

func showTemplates(text []byte) []byte {
	return templateShowRe.ReplaceAllFunc(text, func(m []byte) []byte {
		decoded, err := hex.DecodeString(string(m[len(templatePrefix) : len(m)-2]))
		if err != nil || !utf8.Valid(decoded) {
			return m
		}
		if string(decoded) != templatePrefix && !templateOnlyRe.Match(decoded) {
			return m
		}
		return decoded
	})
}

var templateStyles = []struct {
	marker string
	style  yaml.Style
}{
	{templatePrefix + "s__", yaml.SingleQuotedStyle},
	{templatePrefix + "q__", yaml.DoubleQuotedStyle},
	{templatePrefix + "l__", yaml.LiteralStyle},
	{templatePrefix + "g__", yaml.FoldedStyle},
}

func walkScalars(n *yaml.Node, fn func(*yaml.Node)) {
	if n == nil || n.Kind == yaml.AliasNode {
		return
	}
	if n.Kind == yaml.ScalarNode {
		fn(n)
		return
	}
	for _, child := range n.Content {
		walkScalars(child, fn)
	}
}

func markTemplateStyle(n *yaml.Node) {
	if !strings.Contains(n.Value, templatePrefix) {
		return
	}
	for _, s := range templateStyles {
		if n.Style&s.style != 0 {
			n.Value = s.marker + n.Value
			return
		}
	}
}

func restoreTemplateStyle(n *yaml.Node) {
	for _, s := range templateStyles {
		if rest, ok := strings.CutPrefix(n.Value, s.marker); ok {
			n.Value = rest
			n.Style = s.style
			return
		}
	}
}

func unmarshalConfig(data []byte, out any) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(hideTemplates(data), &doc); err != nil {
		return err
	}
	if doc.Kind == 0 {
		return nil
	}
	walkScalars(&doc, markTemplateStyle)
	return doc.Decode(out)
}

func marshalConfig(v any) ([]byte, error) {
	var doc yaml.Node
	if err := doc.Encode(v); err != nil {
		return nil, err
	}
	walkScalars(&doc, restoreTemplateStyle)
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return showTemplates(out), nil
}
