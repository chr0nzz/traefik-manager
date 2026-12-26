package i18n

import (
	"strings"
	"sync/atomic"
)

const settingsName = "manager.yml"

var usedName atomic.Pointer[string]

func UseSettingsFile(name string) { usedName.Store(&name) }

func SettingsFile() string {
	if name := usedName.Load(); name != nil {
		return *name
	}
	return settingsName
}

func named(text string) string {
	if name := SettingsFile(); name != settingsName && strings.Contains(text, settingsName) {
		return strings.ReplaceAll(text, settingsName, name)
	}
	return text
}
