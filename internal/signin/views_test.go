package signin

import (
	"encoding/json"
	"html"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

var (
	langRe   = regexp.MustCompile(`<html lang="([^"]*)" dir="([^"]*)"`)
	bannerRe = regexp.MustCompile(`(?s)<div class="banner banner-(\w+)"[^>]*>(.*?)</div>`)
	hiddenRe = regexp.MustCompile(`<input type="hidden" name="(\w+)" value="([^"]*)"`)
	inputRe  = regexp.MustCompile(`<input type="(?:password|text)"[^>]* name="(\w+)"`)
	formRe   = regexp.MustCompile(`<form[^>]* action="([^"]*)"`)
	tagRe    = regexp.MustCompile(`<[^>]*>`)
)

var asBrowsersSend = strings.NewReplacer("'", "%27", `"`, "%22", "<", "%3c", ">", "%3e")

func words(markup string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(markup, " "))), " ")
}

func summary(page string) [][]string {
	var out [][]string
	if m := langRe.FindStringSubmatch(page); m != nil {
		out = append(out, []string{"lang", m[1], m[2]})
	}
	for _, m := range bannerRe.FindAllStringSubmatch(page, -1) {
		out = append(out, []string{"banner", m[1], words(m[2])})
	}
	for _, m := range hiddenRe.FindAllStringSubmatch(page, -1) {
		out = append(out, []string{"hidden", m[1], html.UnescapeString(m[2])})
	}
	for _, m := range inputRe.FindAllStringSubmatch(page, -1) {
		out = append(out, []string{"input", m[1]})
	}
	for _, m := range formRe.FindAllStringSubmatch(page, -1) {
		out = append(out, []string{"form", html.UnescapeString(m[1])})
	}
	return out
}

func asText(rows [][]string) string {
	b, _ := json.Marshal(rows)
	return string(b)
}

func TestViewsMatchV1(t *testing.T) {
	m, cases := viewtest.Load(t, filepath.Join("testdata", "views.json.gz"))
	kinds := map[int]int{}
	for _, c := range cases {
		kinds[c.Status]++
	}
	if len(cases) < 10000 || kinds[200] == 0 || kinds[302] == 0 || kinds[403] == 0 || kinds[429] == 0 {
		t.Fatalf("%d cases, %v", len(cases), kinds)
	}
	viewtest.RunCases(t, m, cases, handlers(&pages.Pages{}, "1"), func(i int) viewtest.SamePage {
		if !strings.HasPrefix(cases[i].RespBody, `[["lang"`) {
			return nil
		}
		return func(id string, res *http.Response, body []byte) {
			var want [][]string
			if err := json.Unmarshal([]byte(cases[i].RespBody), &want); err != nil {
				t.Fatal(err)
			}
			for _, row := range want {
				if row[0] == "form" {
					row[1] = asBrowsersSend.Replace(row[1])
				}
			}
			if got := asText(summary(string(body))); got != asText(want) {
				t.Errorf("%s: page\n got %s\nwant %s", id, got, asText(want))
			}
		}
	})
}
