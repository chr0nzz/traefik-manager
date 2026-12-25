package routes

import "strings"

var presetFeatures = []string{"geolocation", "camera", "microphone", "fullscreen", "autoplay",
	"payment", "usb", "display-capture", "accelerometer", "gyroscope", "magnetometer"}

var presetSelfDefault = map[string]bool{"geolocation": true, "camera": true, "microphone": true, "fullscreen": true, "autoplay": true}

var referrerValues = map[string]bool{"no-referrer": true, "strict-origin-when-cross-origin": true, "same-origin": true,
	"strict-origin": true, "origin-when-cross-origin": true}

var presetKeys = map[string]bool{"customResponseHeaders": true, "stsSeconds": true, "stsIncludeSubdomains": true,
	"contentTypeNosniff": true, "frameDeny": true, "referrerPolicy": true}

var permToToken = map[string]string{"self": "(self)", "all": "*", "block": "()"}
var tokenToPerm = map[string]string{"(self)": "self", "*": "all", "()": "block"}

func headersDefaults() *Dict {
	perms := NewDict()
	for _, f := range presetFeatures {
		if presetSelfDefault[f] {
			perms.Set(f, "self")
		} else {
			perms.Set(f, "block")
		}
	}
	out := NewDict()
	out.Set("perms", perms)
	out.Set("hsts", true)
	out.Set("nosniff", true)
	out.Set("frameDeny", true)
	out.Set("referrer", "strict-origin-when-cross-origin")
	return out
}

func permissionsPolicy(perms *Dict) string {
	parts := make([]string, 0, len(presetFeatures))
	for _, f := range presetFeatures {
		v, _ := perms.GetOr(f, "block").(string)
		tok, ok := permToToken[v]
		if !ok {
			tok = "()"
		}
		parts = append(parts, f+"="+tok)
	}
	return strings.Join(parts, ", ")
}

func buildHeaders(t *Dict) *Dict {
	h := NewDict()
	crh := NewDict()
	crh.Set("Permissions-Policy", permissionsPolicy(asDict(t.M["perms"])))
	h.Set("customResponseHeaders", crh)
	if truthy(t.M["hsts"]) {
		h.Set("stsSeconds", int64(31536000))
		h.Set("stsIncludeSubdomains", true)
	}
	if truthy(t.M["nosniff"]) {
		h.Set("contentTypeNosniff", true)
	}
	if truthy(t.M["frameDeny"]) {
		h.Set("frameDeny", true)
	}
	if ref := stripPy(t.M["referrer"].(string)); ref != "" {
		h.Set("referrerPolicy", ref)
	}
	out := NewDict()
	out.Set("headers", h)
	return out
}

func parsePermissions(v any) *Dict {
	s, ok := v.(string)
	if !ok {
		return nil
	}
	perms := NewDict()
	for _, f := range presetFeatures {
		perms.Set(f, "block")
	}
	for _, tok := range strings.Split(s, ",") {
		tok = stripPy(tok)
		if tok == "" || !strings.Contains(tok, "=") {
			return nil
		}
		feat, raw, _ := strings.Cut(tok, "=")
		feat = stripPy(feat)
		val, ok := tokenToPerm[stripPy(raw)]
		if !perms.Has(feat) || !ok {
			return nil
		}
		perms.Set(feat, val)
	}
	return perms
}

func decodeHeaders(body any) *Dict {
	plain, ok := body.(*Dict)
	if !ok || plain.Len() != 1 || !plain.Has("headers") {
		return nil
	}
	h, ok := plain.M["headers"].(*Dict)
	if !ok {
		return nil
	}
	for _, k := range h.Keys {
		if !presetKeys[k] {
			return nil
		}
	}
	t := NewDict()
	perms := NewDict()
	for _, f := range presetFeatures {
		perms.Set(f, "block")
	}
	t.Set("perms", perms)
	t.Set("hsts", false)
	t.Set("nosniff", false)
	t.Set("frameDeny", false)
	t.Set("referrer", "")
	if crh := h.GetOr("customResponseHeaders", nil); crh != nil {
		cd, ok := crh.(*Dict)
		if !ok {
			return nil
		}
		for _, k := range cd.Keys {
			if k != "Permissions-Policy" {
				return nil
			}
		}
		parsed := parsePermissions(cd.GetOr("Permissions-Policy", nil))
		if parsed == nil {
			return nil
		}
		t.Set("perms", parsed)
	}
	if h.Has("stsSeconds") {
		t.Set("hsts", true)
	}
	if h.Has("contentTypeNosniff") {
		t.Set("nosniff", true)
	}
	if h.Has("frameDeny") {
		t.Set("frameDeny", true)
	}
	if h.Has("referrerPolicy") {
		v := h.M["referrerPolicy"]
		s, ok := v.(string)
		if !ok || !referrerValues[s] {
			return nil
		}
		t.Set("referrer", s)
	}
	if !showEq(buildHeaders(t), plain) {
		return nil
	}
	return t
}
