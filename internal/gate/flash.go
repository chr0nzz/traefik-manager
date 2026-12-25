package gate

const flashKey = "_flashes"

type Flash struct {
	Category string
	Message  string
}

func (c *Call) Flash(category, message string) {
	list, _ := c.Get(flashKey).([]any)
	c.Set(flashKey, append(list[:len(list):len(list)], []any{category, message}))
}

func (c *Call) TakeFlashes() []Flash {
	stored, _ := c.Pop(flashKey)
	list, _ := stored.([]any)
	var out []Flash
	for _, item := range list {
		pair, _ := item.([]any)
		if len(pair) != 2 {
			continue
		}
		category, ok := pair[0].(string)
		message, isText := pair[1].(string)
		if ok && isText {
			out = append(out, Flash{category, message})
		}
	}
	return out
}
