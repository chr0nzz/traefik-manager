package settings

import (
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPyIntStringDigitLimit(t *testing.T) {
	for _, c := range []struct {
		in string
		ok bool
	}{
		{"-" + strings.Repeat("1", 4300), true},
		{"+" + strings.Repeat("1", 4300), true},
		{" " + strings.Repeat("1", 4300) + " ", true},
		{"-" + strings.Repeat("1", 4301), false},
		{strings.Repeat("1", 4301), false},
		{strings.Repeat("1_", 4299) + "1", true},
		{strings.Repeat("1_", 4300) + "1", false},
		{"\x1c1", false}, {"1\x1f", false}, {"\u180e1", false}, {"\u30001", true}, {"\u00851", true}, {"\v1\f", true},
	} {
		if _, ok := pyInt(c.in); ok != c.ok {
			t.Errorf("%d chars: got %v want %v", len(c.in), ok, c.ok)
		}
	}
}

func TestHugeRadixIntsSkipDecimalConversion(t *testing.T) {
	start := time.Now()
	v, ok := bigInt(strings.Repeat("f", 4<<20), 16)
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("4 MiB hex took %v", d)
	}
	n, isNum := v.(json.Number)
	if !ok || !isNum || len(n) <= pyMaxStrDigits || !hugeInt(n) {
		t.Fatalf("huge hex: %T %d", v, len(n))
	}
	neg, _ := bigInt("-"+strings.Repeat("f", 4<<20), 16)
	if s := string(neg.(json.Number)); s != "-"+string(n) || intCmp(neg, 0) >= 0 || !truthy(neg) {
		t.Fatal("sign lost")
	}
	hex, _ := bigInt("1"+strings.Repeat("0", 4000), 16)
	oct, _ := bigInt("2"+strings.Repeat("0", 5333), 8)
	other, _ := bigInt("1"+strings.Repeat("0", 3999)+"1", 16)
	if hex != oct || hex == other || keyIdentity(hex) == keyIdentity(other) {
		t.Fatalf("placeholders do not follow the value: %v %v", hex == oct, hex == other)
	}
	edge := strings.Repeat("f", 3600)
	exact, _ := bigInt(edge, 16)
	want, _ := new(big.Int).SetString(edge, 16)
	if string(exact.(json.Number)) != want.String() {
		t.Fatal("values up to 14400 bits are not exact")
	}
	dec, _ := bigInt(strings.Repeat("9", 4400), 10)
	if string(dec.(json.Number)) != strings.Repeat("9", 4400) {
		t.Fatal("decimal text is not exact")
	}
}

func TestWriteRefusesIntsOverDigitLimit(t *testing.T) {
	s := newStore(t, nil, "oQ0Qo3bS2lJt9C6zq0yF3xH1n6m8VvW2kq1Xb5u7Y4A=")
	in := "disabled_routes: {r: {h: 0x" + strings.Repeat("f", 3700) + "}}\n"
	os.WriteFile(s.Path, []byte(in), 0o600)
	if err := s.Update(Changes{}); err == nil {
		t.Fatal("an int over 4300 digits was written")
	}
	if b, _ := os.ReadFile(s.Path); string(b) != in {
		t.Fatal("file changed")
	}
	small := "disabled_routes: {r: {h: 0x" + strings.Repeat("f", 40) + "}}\n"
	os.WriteFile(s.Path, []byte(small), 0o600)
	if err := s.Update(Changes{}); err != nil {
		t.Fatalf("small int: %v", err)
	}
}
