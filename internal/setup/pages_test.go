package setup

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/chr0nzz/traefik-manager/internal/gate"
	"github.com/chr0nzz/traefik-manager/internal/pagecorpus"
	"github.com/chr0nzz/traefik-manager/internal/pages"
	"github.com/chr0nzz/traefik-manager/internal/ratelimit"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
	"github.com/chr0nzz/traefik-manager/internal/signin"
	"github.com/chr0nzz/traefik-manager/internal/traefikctl"
	"github.com/chr0nzz/traefik-manager/internal/viewtest"
)

func TestMain(m *testing.M) {
	time.Local = time.UTC
	os.Exit(m.Run())
}

type container struct {
	ID     string            `json:"id"`
	Name   string            `json:"name"`
	Labels map[string]string `json:"labels"`
}

type fakeDocker struct {
	list   *[]container
	status int
	asked  []string
}

func (f *fakeDocker) RoundTrip(r *http.Request) (*http.Response, error) {
	f.asked = append(f.asked, r.URL.Path)
	if f.list == nil && f.status == 0 {
		return nil, errors.New("no Docker")
	}
	body, status := []byte(`{"ApiVersion": "1.45"}`), http.StatusOK
	if strings.HasSuffix(r.URL.Path, "/containers/json") {
		if f.status != 0 {
			body, status = []byte(`{}`), f.status
		} else {
			rows := []map[string]any{}
			for _, c := range *f.list {
				rows = append(rows, map[string]any{"Id": c.ID, "Names": []string{"/" + c.Name}, "Labels": c.Labels})
			}
			body, _ = json.Marshal(rows)
		}
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(string(body))), Header: http.Header{}, Request: r}, nil
}

func newAPI(d viewtest.Deps, p *pages.Pages, version string, docker http.RoundTripper, git Git) *API {
	p.Random, p.AssetVersion = d.Random, version
	return &API{Sessions: &signin.Sessions{Settings: d.Settings, Notify: d.Notify}, Pages: p, Random: d.Random,
		Failures: &ratelimit.Failures{Lookup: d.Lookup}, Reach: d.Reach, Git: git,
		Routes: &routesapi.API{Settings: d.Settings, Reach: d.Reach, Lookup: d.Lookup, AppDir: d.Dir, Notify: d.Notify, Now: d.Now},
		Docker: &traefikctl.Control{Lookup: d.Lookup, AppDir: d.Dir, Transport: docker}}
}

func containers(t *testing.T, raw json.RawMessage) *[]container {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	list := &[]container{}
	if err := json.Unmarshal(raw, list); err != nil {
		t.Fatal(err)
	}
	return list
}

func TestPagesLikeV1(t *testing.T) {
	p := &pages.Pages{}
	pagecorpus.Run(t, pagecorpus.Endpoints("setup"), func(d pagecorpus.Deps) map[string]gate.Handler {
		raw, _ := json.Marshal(d.Case.Docker)
		return newAPI(d.Deps, p, d.AssetVersion, &fakeDocker{list: containers(t, raw)}, nil).Handlers()
	})
}
