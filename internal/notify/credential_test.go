package notify

import (
	"testing"

	"github.com/chr0nzz/traefik-manager/internal/reach"
)

func TestSecretHeaderThatCannotBeSentIsRefused(t *testing.T) {
	s := NewSender()
	_, err := s.post("http://127.0.0.1:1/x", nil, "", map[string]string{"X-Gotify-Key": "k\u0101"}, nil, nil)
	if err == nil || err.Error() != reach.CredentialText {
		t.Fatalf("got %v", err)
	}
	user, pass := "u", "p\u0101"
	if _, err := s.post("http://127.0.0.1:1/x", nil, "", nil, &user, &pass); err == nil || err.Error() != reach.CredentialText {
		t.Fatalf("basic auth: %v", err)
	}
}
