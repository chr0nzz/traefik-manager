package gate

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const mpB = "----WebKitFormBoundary7MA4YWxkTrZu0gW"

func mpPart(name, value, extra string) string {
	return "--" + mpB + "\r\nContent-Disposition: form-data; name=\"" + name + "\"" + extra + "\r\n\r\n" + value + "\r\n"
}

func mpHeader(ct string) http.Header {
	h := http.Header{}
	h.Set("Content-Type", ct)
	return h
}

func TestMultipartFormReadsBrowserBodies(t *testing.T) {
	ct := "multipart/form-data; boundary=" + mpB
	body := mpPart("csrf_token", "t1", "") + mpPart("configFile", "a.yml", "") + mpPart("f", "\x00\xff", "; filename=\"blob\"\r\nContent-Type: application/octet-stream") +
		mpPart("configFile", "b.yml", "") + mpPart("v", "x\r\n\r\ny\r", "") + "--" + mpB + "--\r\n"
	got, ok := MultipartForm(mpHeader(ct), []byte(body))
	want := [][2]string{{"csrf_token", "t1"}, {"configFile", "a.yml"}, {"configFile", "b.yml"}, {"v", "x\r\n\r\ny\r"}}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q %v", got, ok)
	}
	for _, c := range []string{`multipart/form-data; boundary="` + mpB + `"`, "Multipart/Form-Data; Boundary=" + mpB, "multipart/form-data;boundary=" + mpB} {
		if _, ok := MultipartForm(mpHeader(c), []byte(body)); !ok {
			t.Errorf("%s refused", c)
		}
	}
	if got, ok := MultipartForm(mpHeader(ct), []byte("--"+mpB+"--")); !ok || len(got) != 0 || got == nil {
		t.Fatalf("empty form: %q %v", got, ok)
	}
	pad := strings.Repeat("--b\r\nContent-Disposition: form-data; name=\"p\"\r\n\r\n\r\n", 999)
	if _, ok := MultipartForm(mpHeader("multipart/form-data; boundary=b"), []byte(pad+"--b\r\nContent-Disposition: form-data; name=\"p\"\r\n\r\n\r\n--b--")); !ok {
		t.Fatal("1000 parts refused")
	}
	if _, ok := MultipartForm(mpHeader("multipart/form-data; boundary=b"), []byte(pad+strings.Repeat("--b\r\nContent-Disposition: form-data; name=\"p\"\r\n\r\n\r\n", 2)+"--b--")); ok {
		t.Fatal("1001 parts read")
	}
}

func TestMultipartFormsLikeWerkzeug(t *testing.T) {
	ct := "multipart/form-data; boundary=" + mpB
	end := "--" + mpB + "--"
	good := mpPart("csrf_token", "t1", "") + end + "\r\n"
	head := func(lines string) string { return "--" + mpB + "\r\n" + lines + "\r\n\r\nx\r\n" + end }
	tok := [][2]string{{"csrf_token", "t1"}}
	for name, c := range map[string]struct {
		body string
		want [][2]string
	}{
		"preamble": {"x\r\n" + good, tok}, "epilogue": {good + "x", tok}, "lf": {strings.ReplaceAll(good, "\r\n", "\n"), tok}, "cr": {strings.ReplaceAll(good, "\r\n", "\r"), tok},
		"continuation":         {head("Content-Disposition: form-data;\r\n name=\"a\""), [][2]string{{"a", "x"}}},
		"okhttp":               {mpPart("a", "x", "\r\nContent-Length: 1") + end, [][2]string{{"a", "x"}}},
		"latin-1":              {mpPart("a", "\xe9", "\r\nContent-Type: text/plain; charset=iso-8859-1") + end, [][2]string{{"a", "\u00e9"}}},
		"unquoted":             {head("Content-Disposition: form-data; name=a"), [][2]string{{"a", "x"}}},
		"percent quote":        {mpPart("a%22", "x", "") + end, [][2]string{{`a"`, "x"}}},
		"backslash quote":      {mpPart(`a\"`, "x", "") + end, [][2]string{{`a"`, "x"}}},
		"star":                 {head("Content-Disposition: form-data; name*=UTF-8''a%C3%A9"), [][2]string{{"a\u00e9", "x"}}},
		"two names":            {mpPart("a", "x", "; name=\"b\"") + end, [][2]string{{"b", "x"}}},
		"non-ascii name":       {mpPart("\u00e9", "x", "") + end, [][2]string{{"\u00e9", "x"}}},
		"bad utf-8":            {mpPart("a", "x\xe9", "") + end, [][2]string{{"a", "x\ufffd"}}},
		"boundary in value":    {mpPart("a", "x--"+mpB, "") + end, [][2]string{{"a", "x--" + mpB}}},
		"no name":              {head("Content-Disposition: form-data"), [][2]string{}},
		"file with odd name":   {mpPart("f", "x", "; filename=\"a\u00e9;\\\".yml\"\r\nContent-Type: text/yaml") + good, tok},
		"empty value":          {mpPart("a", "", "") + end, [][2]string{{"a", ""}}},
		"line breaks in value": {mpPart("a", "\r\nx\n", "") + end, [][2]string{{"a", "\r\nx\n"}}},
	} {
		if got, ok := MultipartForm(mpHeader(ct), []byte(c.body)); !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %q %v, want %q", name, got, ok, c.want)
		}
	}
	for name, body := range map[string]string{
		"cut off": mpPart("csrf_token", "t1", ""), "cut in a part": good[:60], "no disposition": head("Content-Type: text/plain"), "no headers": "--" + mpB + "\r\n\r\nx\r\n" + end, "empty": "",
		"header not UTF-8": head("Content-Disposition: form-data; name=\"\xff\""),
	} {
		if got, ok := MultipartForm(mpHeader(ct), []byte(body)); ok {
			t.Errorf("%s: read as %q", name, got)
		}
	}
	for _, c := range []string{"multipart/form-data", "multipart/form-data; boundary=", "multipart/form-data; boundary=zzz", "text/plain; boundary=" + mpB,
		"multipart/form-data; boundary=" + strings.Repeat("a", maxBoundary+1), "multipart/form-data; boundary=\"\u00e9\""} {
		if _, ok := MultipartForm(mpHeader(c), []byte(good)); ok {
			t.Errorf("content type %.60q read", c)
		}
	}
	h := mpHeader(ct)
	h.Add("Content-Type", ct)
	if _, ok := MultipartForm(h, []byte(good)); ok {
		t.Error("two content types read")
	}
}

func TestMultipartTokenIsRead(t *testing.T) {
	for token, want := range map[string]int{"tok": 200, "bad": 403} {
		h := &stubHandler{}
		g, _ := handlerGate(t, h)
		g.handlers["delete_entry"] = h
		r := httptest.NewRequest("POST", "/delete/web", strings.NewReader(mpPart("csrf_token", token, "")+"--"+mpB+"--\r\n"))
		r.Header.Set("Content-Type", "multipart/form-data; boundary="+mpB)
		r.AddCookie(signedIn(t))
		w := httptest.NewRecorder()
		if g.ServeHTTP(w, r); w.Code != want || h.served != (want == 200) {
			t.Errorf("%s: %d, served %v", token, w.Code, h.served)
		}
	}
}
