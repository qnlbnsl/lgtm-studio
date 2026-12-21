package machines_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Stage 2, part 9, sprint B: the owner's agent limit of a machine replaces the machine's own in
// its facts, its record on the Machines page and its standing, until the owner clears it. A limit
// outside 1 to 8,192 is refused, and an approved machine's revision rises with each change.
func TestOwnerAgentLimit(t *testing.T) {
	t.Parallel()
	e := newRegEnv(t)
	m := e.create(t, 7, "limit-host", false)
	if err := e.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := e.reg.SetApproved(ctx, tx, m.ID, "Limit host"); err != nil {
			return err
		}
		return e.reg.ApplyFacts(ctx, tx, m.ID, &linkv1.Facts{Cores: 8, AgentLimit: 126})
	}); err != nil {
		t.Fatal(err)
	}
	set := func(limit uint32) (bool, error) {
		var changed bool
		err := e.write(t, func(ctx context.Context, tx *store.Tx) error {
			var err error
			changed, err = e.reg.SetAgentLimit(ctx, tx, m.ID, limit)
			return err
		})
		return changed, err
	}
	agentLimit := func(machine machines.Machine) uint32 {
		var facts linkv1.Facts
		if err := proto.Unmarshal(machine.Facts, &facts); err != nil {
			t.Fatal(err)
		}
		return facts.GetAgentLimit()
	}

	before := e.mustGet(t, m.ID)
	if changed, err := set(8192); err != nil || !changed {
		t.Fatalf("Setting the limit answered %v, %v.", changed, err)
	}
	limited := e.mustGet(t, m.ID)
	client := machines.Project(limited)
	if agentLimit(limited) != 8192 || client.GetAgentLimit() != 8192 || !client.GetAgentLimitByOwner() ||
		machines.Standing(limited).GetAgentLimit() != 8192 || limited.StateRevision != before.StateRevision+1 {
		t.Fatalf("The limited machine has facts %d, record %d by owner %v, standing %d, revision %d after %d.",
			agentLimit(limited), client.GetAgentLimit(), client.GetAgentLimitByOwner(),
			machines.Standing(limited).GetAgentLimit(), limited.StateRevision, before.StateRevision)
	}
	if changed, err := set(8192); err != nil || changed {
		t.Fatalf("The same limit again answered %v, %v.", changed, err)
	}
	if _, err := set(8193); !errors.Is(err, machines.ErrInvalidAgentLimit) {
		t.Fatalf("A limit of 8193 answered %v.", err)
	}
	if changed, err := set(0); err != nil || !changed {
		t.Fatalf("Clearing the limit answered %v, %v.", changed, err)
	}
	cleared := e.mustGet(t, m.ID)
	if agentLimit(cleared) != 126 || machines.Project(cleared).GetAgentLimitByOwner() || machines.Standing(cleared).AgentLimit != nil {
		t.Fatalf("The cleared machine has facts %d and standing %v.", agentLimit(cleared), machines.Standing(cleared).AgentLimit)
	}
}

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
