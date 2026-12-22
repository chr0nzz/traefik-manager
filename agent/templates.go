package main

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const templatePrefix = "__TM_TPL_"

var (
	templateToken  = templatePrefix + newTemplateNonce() + "_"
	templateHideRe = regexp.MustCompile(`\{\{[^}]*\}\}|__TM_TPL_`)
	templateShowRe = regexp.MustCompile(regexp.QuoteMeta(templateToken) + `([0-9a-f]+)__`)
	templateOnlyRe = regexp.MustCompile(`\A\{\{[^}]*\}\}\z`)
)

func newTemplateNonce() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func hideTemplates(raw []byte) []byte {
	return templateHideRe.ReplaceAllFunc(raw, func(m []byte) []byte {
		return []byte(templateToken + hex.EncodeToString(m) + "__")
	})
}

func showTemplates(text []byte) []byte {
	return templateShowRe.ReplaceAllFunc(text, func(m []byte) []byte {
		decoded, err := hex.DecodeString(string(m[len(templateToken) : len(m)-2]))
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
	{templateToken + "s__", yaml.SingleQuotedStyle},
	{templateToken + "q__", yaml.DoubleQuotedStyle},
	{templateToken + "l__", yaml.LiteralStyle},
	{templateToken + "g__", yaml.FoldedStyle},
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
	if !strings.Contains(n.Value, templateToken) {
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

var templateSpanRe = regexp.MustCompile(`\{\{[^}]*\}\}`)

func walkKeys(n *yaml.Node, fn func(*yaml.Node)) {
	if n == nil || n.Kind == yaml.AliasNode {
		return
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Kind == yaml.ScalarNode {
				fn(n.Content[i])
			}
		}
	}
	for _, child := range n.Content {
		walkKeys(child, fn)
	}
}

func showTemplateKey(n *yaml.Node) {
	if strings.Contains(n.Value, templateToken) {
		n.Value = string(showTemplates([]byte(n.Value)))
	}
}

func hideTemplateKey(n *yaml.Node) {
	if strings.Contains(n.Value, "{{") {
		n.Style = 0
		n.Value = templateSpanRe.ReplaceAllStringFunc(n.Value, func(m string) string {
			return templateToken + hex.EncodeToString([]byte(m)) + "__"
		})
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
	walkKeys(&doc, showTemplateKey)
	return doc.Decode(out)
}

func marshalConfig(v any) ([]byte, error) {
	var doc yaml.Node
	if err := doc.Encode(v); err != nil {
		return nil, err
	}
	walkKeys(&doc, hideTemplateKey)
	walkScalars(&doc, restoreTemplateStyle)
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	return showTemplates(out), nil
}
