package acmestore

import (
	"encoding/hex"
	"testing"
)

func TestBase64LikePython311(t *testing.T) {
	for _, c := range []struct {
		in, out string
		ok      bool
	}{
		{"+a=0= ==0", "f9ad", true},
		{"Z=aa=0", "65a6", true},
		{"++=00a+a ", "", false},
		{" +=0a+00  a", "", false},
		{"=0=+/0", "d3eff4", true},
		{"+=++a+///+", "", false},
		{"a//++ 0=+0", "6bfffefb4fb4", true},
		{"==00a=00a+Z", "d346", true},
		{" =Za+0 ", "65afb4", true},
		{"== 0//", "", false},
		{"a//a=a ", "", false},
		{"/==0/=Z", "ff4f", true},
		{"0/Z= = ", "d3f6", true},
		{"==Za =0", "", false},
		{"a=Za  ", "", false},
		{"Z=Z0=00=ZZZ", "659d", true},
		{"0Z=+00/==/0", "d19fb4d3", true},
		{"aZ==+a 0 =", "69", true},
		{"=0 =+ + += ", "d3efbe", true},
		{"a/ =0Z =/0", "", false},
		{"=0+=0aZ+0/=", "d3ed1a67ed3f", true},
		{"/a a+Z====", "", false},
		{"a a= =", "69", true},
		{"=== 0/=0Z", "d3fd19", true},
		{" a0=a ", "", false},
		{"aaa+/a =a0", "69a6befda6b4", true},
		{"/00 Z==00=Z", "", false},
		{"+==+==a 0", "fb", true},
		{"0=+Z+Z/Z0 ", "d3e67e67f674", true},
		{"==/+a/", "ffe6bf", true},
		{"0++a0Z===", "d3ef9ad1", true},
		{"+0ZZ+=Z=Z", "", false},
		{"0=+Z/\n= =", "d3e67f", true},
		{"Z/Za=ZZ  =", "", false},
		{"/=a a  ", "", false},
		{" 00=Z=", "d346", true},
		{"/+Z=  ", "ffe6", true},
		{"=ZZ+===0a0", "659f", true},
		{" /+0Z=aZ0+/", "", false},
		{"Za ==0a", "65", true},
	} {
		got, ok := decodeBase64(c.in)
		if ok != c.ok || (ok && hex.EncodeToString(got) != c.out) {
			t.Errorf("%q: %x %v, want %s %v", c.in, got, ok, c.out, c.ok)
		}
	}
}

func TestTruncatedEscapeLikePython311(t *testing.T) {
	if _, err := parseJSON(`"\u0041`); err == nil || err.Error() != `Invalid \uXXXX escape: line 1 column 3 (char 2)` {
		t.Fatalf("%v", err)
	}
}
