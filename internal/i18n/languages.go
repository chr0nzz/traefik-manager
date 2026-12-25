package i18n

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
)

//go:embed languages.json
var languagesJSON []byte

type languageName struct {
	Name     string `json:"name"`
	NonASCII bool   `json:"non_ascii"`
	Fold     string `json:"fold"`
	RTL      bool   `json:"rtl"`

	Plural map[string]int64 `json:"plural"`
}

var languageNames = func() map[string]languageName {
	m := map[string]languageName{}
	if err := json.Unmarshal(languagesJSON, &m); err != nil {
		panic(err)
	}
	return m
}()

var regionForScript = map[string]string{"Hans": "CN", "Hant": "TW", "Latn": "", "Cyrl": ""}

var regionForLanguage = map[string]string{
	"ar": "", "bn": "BD", "cs": "CZ", "da": "DK", "de": "DE", "el": "GR", "es": "ES",
	"fa": "IR", "fi": "FI", "fr": "FR", "he": "IL", "hi": "IN", "hu": "HU", "id": "ID",
	"it": "IT", "ja": "JP", "ko": "KR", "nb": "NO", "nl": "NL", "nn": "NO", "no": "NO",
	"pl": "PL", "pt": "PT", "ro": "RO", "ru": "RU", "sk": "SK", "sl": "SI", "sr": "RS",
	"sv": "SE", "th": "TH", "tr": "TR", "uk": "UA", "vi": "VN", "zh": "CN",
}

func isAlpha(s string) bool {
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return s != ""
}

func titleASCII(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + strings.ToLower(s[1:])
}

func RegionFor(tag string) string {
	if tag == DefaultTag {
		tag = SourceTag
	}
	parts := strings.Split(strings.ReplaceAll(tag, "_", "-"), "-")
	language := strings.ToLower(parts[0])
	for _, part := range parts[1:] {
		if len(part) == 2 && isAlpha(part) {
			return strings.ToUpper(part)
		}
		if len(part) == 4 && isAlpha(part) {
			if region := regionForScript[titleASCII(part)]; region != "" {
				return region
			}
		}
	}
	return regionForLanguage[language]
}

func CodeFor(tag string, tags []string) string {
	primary, _, _ := strings.Cut(tag, "-")
	n := 0
	for _, t := range tags {
		if p, _, _ := strings.Cut(t, "-"); p == primary {
			n++
		}
	}
	if n > 1 {
		if tag == DefaultTag {
			return strings.ToUpper(SourceTag)
		}
		return strings.ToUpper(tag)
	}
	return strings.ToUpper(primary)
}

type LanguageOption struct {
	Tag    string `json:"tag"`
	Name   string `json:"name"`
	Code   string `json:"code"`
	Region string `json:"region"`
}

func (c *Catalogs) LanguageOptions() []LanguageOption {
	tags := c.Tags()
	type keyed struct {
		opt LanguageOption
		key languageName
	}
	list := make([]keyed, 0, len(tags))
	for _, tag := range tags {
		known, ok := languageNames[tag]
		if !ok {
			name := strings.ToUpper(tag[:1]) + tag[1:]
			known = languageName{Name: name, Fold: strings.ToLower(name)}
		}
		list = append(list, keyed{
			opt: LanguageOption{Tag: tag, Name: known.Name, Code: CodeFor(tag, tags), Region: RegionFor(tag)},
			key: known,
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.key.NonASCII != b.key.NonASCII {
			return !a.key.NonASCII
		}
		if a.key.Fold != b.key.Fold {
			return a.key.Fold < b.key.Fold
		}
		return a.opt.Tag < b.opt.Tag
	})
	out := make([]LanguageOption, len(list))
	for i, k := range list {
		out[i] = k.opt
	}
	return out
}
