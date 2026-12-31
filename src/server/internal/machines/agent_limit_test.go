package machines_test

import (
	"context"
	"crypto/ed25519"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// A new join token names the owner's public address when one is set, and LGTM_PUBLIC_URL when
// it is empty.
func TestJoinTokenAddress(t *testing.T) {
	t.Parallel()
	e := newRegEnv(t)
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	tokens := machines.NewTokens(e.s, e.reg, machines.Issuer{PublicURL: "http://127.0.0.1:9000", ServerKey: public})
	owner := ""
	tokens.SetPublicAddress(func(context.Context) (string, error) { return owner, nil })
	for _, tc := range []struct{ owner, want string }{
		{"", "http://127.0.0.1:9000"},
		{"https://studio.example.com", "https://studio.example.com"},
	} {
		owner = tc.owner
		token, err := tokens.Create(t.Context(), machines.TokenOptions{})
		if err != nil {
			t.Fatalf("Creating a token failed: %v", err)
		}
		decoded, err := machines.DecodeToken(token.Text)
		if err != nil || token.Address != tc.want || decoded.GetAddress() != tc.want {
			t.Fatalf("With the public address %q the token names %q, %v.", tc.owner, token.Address, err)
		}
	}
}
