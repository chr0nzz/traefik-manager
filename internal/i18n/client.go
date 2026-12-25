package i18n

type ClientCatalog struct {
	Locale   string         `json:"locale"`
	Plural   map[string]int `json:"plural"`
	Messages map[string]any `json:"messages"`
}

func (c *Catalogs) ClientCatalog(tag string) *ClientCatalog {
	if tag = c.Normalize(tag); tag == "" {
		tag = DefaultTag
	}
	c.mu.Lock()
	known := c.client[tag]
	c.mu.Unlock()
	if known != nil {
		return known
	}
	made := c.clientCatalog(tag)
	c.mu.Lock()
	c.client[tag] = made
	c.mu.Unlock()
	return made
}

func (c *Catalogs) clientCatalog(tag string) *ClientCatalog {
	t := c.For(tag)
	out := &ClientCatalog{Locale: tag, Plural: t.browserPlurals(tag), Messages: map[string]any{}}
	if t.cat == nil {
		return out
	}
	pot := c.template()
	wanted := func(key string) bool { return !pot.read || pot.browser[key] }
	for key, text := range t.cat.singular {
		if wanted(key) {
			out.Messages[key] = text
		}
	}
	for key, forms := range t.cat.plural {
		if !wanted(key) {
			continue
		}
		size := 0
		for i := range forms {
			size = max(size, i+1)
		}
		list := make([]string, size)
		for i, text := range forms {
			list[i] = text
		}
		out.Messages[key] = list
	}
	return out
}

func (t *Translations) browserPlurals(tag string) map[string]int {
	first := languageNames[tag].Plural
	if t.cat == nil || first == nil {
		return map[string]int{"one": 0, "other": 1}
	}
	out := map[string]int{}
	for category, n := range first {
		form, err := t.plural(n)
		if err != nil {
			return map[string]int{"one": 0, "other": 1}
		}
		out[category] = int(form)
	}
	return out
}

func Direction(tag string) string {
	if languageNames[tag].RTL {
		return "rtl"
	}
	return "ltr"
}
