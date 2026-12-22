package link

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// A write under the machine's lock may replace the text of a stored message after the sender
// claimed the command, as the purge of a board post does (issue 326). The sender reads the stored
// command again under that lock, so the frame that leaves carries the stored text and never the
// copy that the claim read.
func TestCommandSendCarriesTheStoredMessage(t *testing.T) {
	t.Parallel()
	const before, after = "The text that the claim read.", "The text that the store holds."
	probe := newCommandWireProbe()
	claim, resumeClaim := storetest.Signal(t)
	defer resumeClaim()
	claimed := make(chan *linkv1.Command, 1)
	probe.afterClaim = func(ctx context.Context, cmd *linkv1.Command) error {
		claimed <- proto.CloneOf(cmd)
		select {
		case <-claim:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	m, key := f.register(t, "command stored text")
	f.approve(t, m.ID)
	prompt := func(text string) *linkv1.Command {
		return &linkv1.Command{Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
			AgentId: "0193b6f2-7c55-7d3a-9a51-6f1d5e2c4a11", StartId: "0193b6f2-7c55-7d3a-9a51-6f1d5e2c4a12", Turn: 2, Text: text,
		}}}
	}
	var id string
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, m.ID); err != nil {
			return err
		}
		var err error
		id, err = f.state.EnqueueCommand(ctx, tx, m.ID, prompt(before), 2*time.Minute)
		return err
	}); err != nil {
		t.Fatal("The production queue did not save the fixture message.")
	}
	server := commandListener(t, f, map[string]*commandWireProbe{"first": probe})
	// The wrapped writer recognizes only uncompressed response envelopes.
	client := linkv1connect.NewLinkServiceClient(handshakeHTTPClient(t), server.URL, connect.WithAcceptCompression("gzip", nil, nil))
	openCommandStream(t, f, client, m, key, "first")
	select {
	case cmd := <-claimed:
		if cmd.GetId() != id || cmd.GetPrompt().GetText() != before {
			t.Fatal("The claim did not read the queued message.")
		}
	case <-probe.closed:
		t.Fatal("Open ended before the claim of the queued message.")
	case <-time.After(3 * time.Second):
		t.Fatal("Open did not claim the queued message.")
	}

	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.r.Lock(ctx, tx, m.ID); err != nil {
			return err
		}
		payload, err := proto.Marshal(prompt(after))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE link_commands SET payload = $2 WHERE id = $1", id, payload)
		return err
	}); err != nil {
		t.Fatal("The fixture could not replace the stored message in the claim gap.")
	}
	resumeClaim()

	flush := watchCommandFlush(t, probe)
	if flush.frame.GetId() != id || flush.frame.GetAttempt() != 1 || flush.frame.GetPrompt().GetText() != after {
		t.Errorf("The command left with the text %q, want the stored text %q.", flush.frame.GetPrompt().GetText(), after)
	}
	if err := <-flush.done; err != nil {
		t.Fatal("The command's flush failed.")
	}
}
