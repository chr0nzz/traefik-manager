package settings

type Accent struct {
	Dark  string
	Light string
}

var presetAccents = map[string]Accent{
	"default":  {Dark: "#858b94", Light: "#63686e"},
	"classic":  {Dark: "#24a1de", Light: "#0969da"},
	"graphite": {Dark: "#8fb4e8", Light: "#3a5f96"},
	"clay":     {Dark: "#e0987a", Light: "#9c4a2a"},
	"black":    {Dark: "#24a1de", Light: "#0860c4"},
	"harbor":   {Dark: "#5fb8c9", Light: "#0f6b7d"},
}

func AccentOf(prefs any) Accent {
	clean := SanitizeUIPrefs(prefs)
	if own, _ := clean.Get("accentColor"); own != nil && own != "" {
		return Accent{Dark: own.(string), Light: own.(string)}
	}
	preset, _ := clean.Get("themePreset")
	name, _ := preset.(string)
	if a, ok := presetAccents[name]; ok {
		return a
	}
	return presetAccents[ThemePresets[0]]
}
