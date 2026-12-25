package crowdsec

import (
	"compress/gzip"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/i18n"
	"github.com/chr0nzz/traefik-manager/internal/notify"
	"github.com/chr0nzz/traefik-manager/internal/pyjson"
	"github.com/chr0nzz/traefik-manager/internal/settings"
	"github.com/chr0nzz/traefik-manager/internal/yamlrt"
)

func vectors(t *testing.T, name string) []any {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "vectors.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(zr)
	dec.UseNumber()
	v, err := pyjson.DecodeValue(dec)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := get(v, name).([]any)
	if len(list) == 0 {
		t.Fatalf("no %s", name)
	}
	return list
}

func TestConfigLikeV1(t *testing.T) {
	for _, c := range vectors(t, "configs") {
		env := map[string]string{}
		for _, it := range get(c, "env").(yamlrt.Map) {
			env[it.Key] = it.Value.(string)
		}
		cfg := FromSettings(get(c, "saved").(yamlrt.Map), func(k string) string { return env[k] })
		want := get(c, "want")
		got := yamlrt.Map{{Key: "url", Value: cfg.URL}, {Key: "key", Value: cfg.Key}, {Key: "machine", Value: cfg.MachineID}, {Key: "password", Value: cfg.Password},
			{Key: "cert", Value: cfg.Files.Cert}, {Key: "client_key", Value: cfg.Files.Key}, {Key: "ca", Value: cfg.Files.CA},
			{Key: "connect", Value: int64(cfg.Connect.Seconds())}, {Key: "read", Value: int64(cfg.Read.Seconds())}, {Key: "limit", Value: cfg.AlertLimit},
			{Key: "fresh", Value: int64(cfg.Fresh.Seconds())}, {Key: "has_cert", Value: cfg.HasCert()}, {Key: "has_machine", Value: cfg.HasMachine()},
			{Key: "fp", Value: cfg.fingerprint()}}
		for _, it := range got {
			if w := get(want, it.Key); !reflect.DeepEqual(it.Value, w) {
				t.Errorf("%v %v: %s %v, v1 %v", get(c, "saved"), env, it.Key, it.Value, w)
			}
		}
	}
}

func TestDurationsLikeV1(t *testing.T) {
	for _, c := range vectors(t, "durations") {
		got, ok := durationSeconds(get(c, "raw"))
		want, has := number(get(c, "want"))
		if ok != has || math.Abs(got-want) > 1e-12*math.Abs(want) {
			t.Errorf("%v: %v %v, v1 %v", get(c, "raw"), got, ok, get(c, "want"))
		}
	}
}

func TestMomentsLikeV1(t *testing.T) {
	for _, c := range vectors(t, "moments") {
		got, ok := parseMoment(get(c, "raw").(string))
		want, has := number(get(c, "want"))
		if ok != has || (ok && seconds(got) != want) {
			t.Errorf("%q: %v %v, v1 %v", get(c, "raw"), got, ok, get(c, "want"))
		}
	}
}

func TestLocalAlertsLikeV1(t *testing.T) {
	for _, c := range vectors(t, "local") {
		if got := isLocal(get(c, "alert")); got != get(c, "want") {
			t.Errorf("%v: %v", get(c, "alert"), got)
		}
	}
}

func stored(v any) any {
	if s, ok := v.(*i18n.Spec); ok {
		return notify.SpecValue(s)
	}
	return v
}

func sameValue(a, b any) bool {
	x, err1 := AppendJSON(nil, a, true)
	y, err2 := AppendJSON(nil, b, true)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

func TestSummariesLikeV1(t *testing.T) {
	for _, c := range vectors(t, "windows") {
		since, _ := get(c, "since").(string)
		if got := stored(WindowLabel(since)); !sameValue(got, get(c, "want")) {
			t.Errorf("window %q: %v, v1 %v", since, got, get(c, "want"))
		}
	}
	for _, c := range vectors(t, "summaries") {
		var label any = WindowLabel(settings.PyStr(get(c, "window")))
		got := Summarise(get(c, "alerts").([]any), label)
		if got == nil {
			if get(c, "want") != nil {
				t.Errorf("%v: nothing, v1 %v", get(c, "alerts"), get(c, "text"))
			}
			continue
		}
		if !sameValue(stored(got), get(c, "want")) || i18n.Render(got, i18n.Null) != get(c, "text") {
			t.Errorf("%v\n got %v\n v1 %v", get(c, "alerts"), i18n.Render(got, i18n.Null), get(c, "text"))
		}
	}
}
