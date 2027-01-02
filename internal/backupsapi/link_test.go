package backupsapi

import (
	"context"
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/reach"
	"github.com/chr0nzz/traefik-manager/internal/routesapi"
)

type sentOnly struct{ seen *reach.Request }

func (s *sentOnly) Get(context.Context, string) (*reach.Response, error) { return nil, nil }

func (s *sentOnly) Send(_ context.Context, r *reach.Request) (*reach.Response, error) {
	s.seen = r
	return &reach.Response{Status: 200}, nil
}

func TestTheBackupAsksLikeEveryOtherCall(t *testing.T) {
	for _, strong := range []bool{true, false} {
		out := &sentOnly{}
		a := &API{Reach: &reach.Client{Getter: out}}
		if _, err := a.agentGet(t.Context(), &routesapi.AgentInfo{URL: "https://a.invalid", APIKey: "k", Strong: strong}, "/api/configs"); err != nil || out.seen.Strong != strong || out.seen.Header["X-Api-Key"] != "k" {
			t.Errorf("%v: %+v", strong, out.seen)
		}
	}
}
