package routes

import (
	"net/url"
	"strings"

	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

const yamlLineBreaks = "\n\r\u0085\u2028\u2029"

var lineSplitFields = map[string]bool{"tlsWildcardSans": true, "peerCertSans": true, "tcpPeerCertSans": true,
	"backendsJsonHttp": true, "backendsJsonTcp": true, "backendsJsonUdp": true}

func checkFormText(v url.Values) {
	for k, vs := range v {
		for _, s := range vs {
			if strings.Contains(s, "__TM_") {
				stop("template marker text in a form value: v1 keeps it literal")
			}
			if !lineSplitFields[k] && strings.ContainsAny(s, yamlLineBreaks) {
				stop("line break in a form value: ruamel indents it differently")
			}
		}
	}
}

func checkJSONText(v any) {
	switch x := v.(type) {
	case string:
		if strings.ContainsAny(x, yamlLineBreaks) {
			stop("line break in a backend value: ruamel indents it differently")
		}
		if strings.Contains(x, "__TM_") {
			stop("template marker text in a backend value: v1 keeps it literal")
		}
	case yamlrt.Map:
		for _, it := range x {
			checkJSONText(it.Key)
			checkJSONText(it.Value)
		}
	case []any:
		for _, e := range x {
			checkJSONText(e)
		}
	}
}
