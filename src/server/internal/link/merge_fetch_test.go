package link

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// An earlier runner of the same link revision ignores fetch_only and merges into the main checkout.
func TestMergeFetchNeedsARunnerThatOnlyFetches(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, make([]byte, 32), "mixed revisions")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)
	cursor := new(commandCursor)
	var settled []Settlement
	f.state.commandSettled[CommandMergeBranch] = func(_ context.Context, _ *store.Tx, s Settlement) error {
		settled = append(settled, s)
		return nil
	}
	sync := func(fetchOnly bool) *linkv1.Command {
		return &linkv1.Command{Action: &linkv1.Command_MergeBranch{MergeBranch: &linkv1.MergeBranch{
			OperationId: actionRun, ResolvedPath: "/work/shop", Target: "main", Branch: "lgtm-studio-import",
			GithubSync: &linkv1.GitHubMergeSync{FolderId: revisionFourItem, Commit: strings.Repeat("c", 40), Repository: "octo/shop", FetchOnly: fetchOnly},
		}}}
	}
	for _, tc := range []struct {
		name                           string
		fetchOnly, advertised, allowed bool
	}{
		{"fetch on an earlier runner", true, false, false},
		{"fetch on a current runner", true, true, true},
		{"ordinary sync on an earlier runner", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the machine fixture and its stream.
			row := seedClaimRow(t, f, m.ID, sync(tc.fetchOnly), time.Now().Add(time.Minute))
			command := claimAt(t, f, m.ID, stream.ID, cursor)
			wrote := false
			ctx := context.WithValue(t.Context(), commandSessionKey{}, &commandSession{handle: &Handle{fetchesMergeCommit: tc.advertised}})
			sent, err := f.state.sendClaimed(ctx, m.ID, stream.ID, command, func(context.Context) error {
				wrote = true
				return nil
			})
			if err != nil || sent != tc.allowed || wrote != tc.allowed {
				t.Fatalf("sent %v, wrote %v, error %v", sent, wrote, err)
			}
			if !tc.allowed && !storetest.Scalar[bool](t, f.obs, "SELECT policy_refused AND outcome = 'failed' AND payload IS NULL AND NOT dispatched FROM link_commands WHERE id=$1", row.id) {
				t.Fatal("the withheld fetch was not settled")
			}
			if !tc.allowed && (len(settled) != 1 || !settled[0].RunnerTooOld) {
				t.Fatal("the project does not learn why the fetch was withheld", settled)
			}
		})
	}
}

func TestHandshakeKeepsTheFetchCapability(t *testing.T) {
	t.Parallel()
	for i, advertised := range []bool{false, true} {
		f := newHandshakeFixture(t, handshakeFixtureOptions{})
		m, key := f.register(t, "runner")
		f.approve(t, m.ID)
		peer := startHandshake(t, f.wire(t, handshakeWireOptions{}), nil)
		hello := helloFrame(m.ID, LinkRevision, byte(i+1))
		hello.GetHello().FetchesMergeCommit = advertised
		sendHandshake(t, peer, hello)
		challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
		sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
		requireWelcome(t, peer)
		f.hub.mu.Lock()
		current := f.hub.machines[m.ID].current
		f.hub.mu.Unlock()
		if current == nil || current.fetchesMergeCommit != advertised {
			t.Fatal("the stream lost what the runner advertised", advertised)
		}
	}
}
