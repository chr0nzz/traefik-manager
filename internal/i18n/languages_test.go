package i18n

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestLanguageOptionsMatchV1(t *testing.T) {
	raw, err := os.ReadFile("testdata/language_options.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Tags    []string         `json:"tags"`
		Options []LanguageOption `json:"options"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 5 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, tc := range cases {
		c := &Catalogs{tags: tc.Tags}
		if got := c.LanguageOptions(); !reflect.DeepEqual(got, tc.Options) {
			t.Errorf("tags %v:\n got %+v\nwant %+v", tc.Tags, got, tc.Options)
		}
	}
}
