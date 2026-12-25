package traefikctl

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

const labelled = `[
 {"Id":"1","Names":["/db"],"Labels":{"traefik-manager.static-config":"/wrong.yml"}},
 {"Id":"2","Names":["/web/proxy","/edge"],"Labels":{"traefik-manager.role":"traefik","traefik-manager.restart-method":"socket","traefik-manager.static-config":"/etc/traefik/traefik.yml"}},
 {"Id":"3","Names":["/traefik"],"Labels":{"traefik-manager.static-config":"/second.yml"}}]`

func TestLabels(t *testing.T) {
	for _, c := range []struct {
		name string
		env  map[string]string
		list string
		want map[string]string
	}{
		{"role", nil, labelled, map[string]string{"RESTART_METHOD": "socket", "STATIC_CONFIG_PATH": "/etc/traefik/traefik.yml", "TRAEFIK_CONTAINER": "edge"}},
		{"set values win", map[string]string{"RESTART_METHOD": "proxy", "STATIC_CONFIG_PATH": "/mine.yml", "TRAEFIK_CONTAINER": "x"}, labelled, map[string]string{}},
		{"empty values do not", map[string]string{"RESTART_METHOD": "", "STATIC_CONFIG_PATH": "", "TRAEFIK_CONTAINER": ""}, labelled,
			map[string]string{"RESTART_METHOD": "socket", "STATIC_CONFIG_PATH": "/etc/traefik/traefik.yml", "TRAEFIK_CONTAINER": "edge"}},
		{"by name", nil, `[{"Names":["/other"]},{"Names":["/traefik"],"Labels":null}]`, map[string]string{"TRAEFIK_CONTAINER": "traefik"}},
		{"by configured name", map[string]string{"TRAEFIK_CONTAINER": "db"}, labelled, map[string]string{"STATIC_CONFIG_PATH": "/wrong.yml"}},
		{"nul", nil, `[{"Names":["/traefik"],"Labels":{"traefik-manager.static-config":"/a\u0000b"}}]`, map[string]string{"TRAEFIK_CONTAINER": "traefik"}},
		{"none", nil, `[]`, map[string]string{}},
		{"page", nil, `<html>`, map[string]string{}},
	} {
		f := newFake(map[string]func(http.ResponseWriter, *http.Request){listURL: say(200, c.list)})
		env := map[string]string{"DOCKER_HOST": overTCP(t, f)}
		for k, v := range c.env {
			env[k] = v
		}
		var logs logged
		if got := control(env).ReadLabels(context.Background(), logs.at("INFO"), logs.at("WARNING")); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
		if got := joined(f.requests()); got != versionURL+"\n"+listURL+"?limit=-1&all=0&size=0&trunc_cmd=0" {
			t.Errorf("%s: asked\n%s", c.name, got)
		}
	}
}

func TestUnsupportedHostReadsNoLabelsAndSaysSo(t *testing.T) {
	var logs logged
	got := control(map[string]string{"DOCKER_HOST": "ssh://u@h"}).ReadLabels(context.Background(), logs.at("INFO"), logs.at("WARNING"))
	if !reflect.DeepEqual(got, map[string]string{}) || !strings.Contains(logs.text(), "DOCKER_HOST cannot be used") {
		t.Fatalf("%v %s", got, logs.text())
	}
}

func TestRefusedLabelsAreLogged(t *testing.T) {
	all := map[string]string{"STATIC_CONFIG_PATH": "/a.yml", "TRAEFIK_CONTAINER": "t", "RESTART_METHOD": "proxy"}
	for _, missing := range []string{"", "STATIC_CONFIG_PATH", "TRAEFIK_CONTAINER", "RESTART_METHOD"} {
		env := map[string]string{"DOCKER_HOST": overTCP(t, newFake(nil))}
		for k, v := range all {
			if k != missing {
				env[k] = v
			}
		}
		want := "WARNING"
		if missing == "" {
			want = "INFO"
		}
		var logs logged
		control(env).ReadLabels(context.Background(), logs.at("INFO"), logs.at("WARNING"))
		if !strings.HasPrefix(logs.text(), want+" The Docker API refused to list containers") {
			t.Errorf("without %q: %q", missing, logs.text())
		}
	}
}

func TestSlowDockerDoesNotHoldTheStart(t *testing.T) {
	short(t, &labelTimeout, 100*time.Millisecond)
	stop := make(chan struct{})
	defer close(stop)
	f := newFake(map[string]func(http.ResponseWriter, *http.Request){listURL: func(w http.ResponseWriter, r *http.Request) { <-stop }})
	var logs logged
	start := time.Now()
	control(map[string]string{"DOCKER_HOST": overTCP(t, f)}).ReadLabels(context.Background(), logs.at("INFO"), logs.at("WARNING"))
	if time.Since(start) > 5*time.Second || !strings.Contains(logs.text(), "did not answer") {
		t.Fatalf("%v %q", time.Since(start), logs.text())
	}
}
