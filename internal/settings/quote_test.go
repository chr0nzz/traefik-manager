package settings

import (
	"strings"
	"testing"
)

func TestAMissingQuoteInANameIsAnError(t *testing.T) {
	for _, text := range []string{
		"{\n  \"setup_complete\": true,\n  otp_enabled\": true,\n  \"domains\": [\"a.test\"]\n}\n",
		"{\n  \"setup_complete\": true,\n  otp_enabled\": true\n}\n",
		"\ufeff\n{\"setup_complete\": true,\n  otp_enabled\": true}\n",
	} {
		if data, err := Document([]byte(text)); err == nil || !strings.Contains(err.Error(), "line 3") {
			t.Errorf("%q: %v, %v", text, data, err)
		}
	}
	for _, text := range []string{
		"{\n  \"setup_complete\": true,\n  otp_enabled: true,\n}\n",
		"{\"notes\": \"a \\\"quote\\\"\", \"ui_prefs\": {\"a\\\"b\": 1}}",
		"setup_complete: true\notp_enabled\": true\n",
	} {
		if _, err := Document([]byte(text)); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}
