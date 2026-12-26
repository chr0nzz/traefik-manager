package i18n

import "testing"

func TestTextsNameTheSettingsFileInUse(t *testing.T) {
	t.Cleanup(func() { usedName.Store(nil) })
	if got := Null.Gettext("Correct it in manager.yml"); got != "Correct it in manager.yml" {
		t.Error(got)
	}
	UseSettingsFile("manager.json")
	if got := Null.Gettext("Correct it in manager.yml"); got != "Correct it in manager.json" {
		t.Error(got)
	}
	german := &Translations{cat: &catalog{singular: map[string]string{"Fix manager.yml": "manager.yml korrigieren"}}}
	if got := german.Gettext("Fix manager.yml"); got != "manager.json korrigieren" {
		t.Error(got)
	}
}
