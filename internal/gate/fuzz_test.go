package gate

import (
	"net/http"
	"testing"
	"time"
	"unicode/utf8"
)

func FuzzForms(f *testing.F) {
	f.Add("multipart/form-data; boundary=x", []byte("--x\r\nContent-Disposition: form-data; name=\"a\"\r\n\r\nb\r\n--x--\r\n"))
	f.Add("multipart/form-data; boundary=\"x y\"", []byte("junk\n--x y\nContent-Disposition: form-data; name*=utf-8''%ff\n\nb"))
	f.Add("multipart/form-data", []byte("--"))
	f.Add("application/x-www-form-urlencoded", []byte("a=%ff&b=%zz&=;&&a"))
	f.Fuzz(func(t *testing.T, ctype string, body []byte) {
		start := time.Now()
		parts, _ := MultipartForm(http.Header{"Content-Type": {ctype}}, body)
		fields, _ := formFields(body)
		queryFirst(string(body), "a")
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%d bytes took %v", len(body), took)
		}
		for _, field := range append(parts, fields...) {
			if !utf8.ValidString(field[0]) || !utf8.ValidString(field[1]) {
				t.Errorf("%q %q: %q is not UTF-8", ctype, body, field)
			}
		}
	})
}
