package agents

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSendMessageFileReference(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	foreign := f.idleLead(t, f.connected)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET branch = 'fixture', worktree_path = '/fixture/worktree' WHERE id IN ($1, $2)", lead.agent, foreign.agent)
		return err
	})

	send := func(checkout, path, key string) (*webv1.SendMessageResponse, *webv1.MessageReference, error) {
		ref := &webv1.MessageReference{Target: &webv1.MessageReference_File{File: &webv1.MessageFileReference{
			CheckoutAgentId: checkout, Path: path,
		}}}
		reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
			AgentId: lead.agent, Text: actionMessage, References: []*webv1.MessageReference{ref},
		}, key)
		return reply, ref, err
	}

	before := f.observe(t, lead)
	for _, path := range []string{"/notes/MEMORY.md", "notes/../MEMORY.md", ".GIT/config", "notes//MEMORY.md"} {
		if _, _, err := send(lead.agent, path, actionKey(t)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("Path %q returned %v, want invalid_argument.", path, err)
		}
	}
	if _, _, err := send(foreign.agent, "notes/MEMORY.md", actionKey(t)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("The other checkout returned %v, want invalid_argument.", err)
	}
	f.requireNoAction(t, lead, before)

	const path = "notes/MEMORY\n.md"
	key := actionKey(t)
	reply, ref, err := send(lead.agent, path, key)
	requireActionReply(t, err)
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if len(prompts) != 1 || !strings.Contains(prompts[0].GetPrompt().GetText(), `- File "notes/MEMORY\n.md"`) {
		t.Fatalf("The prompt does not contain the quoted file path: %v", prompts)
	}
	reads := readThreadItem(t, f, lead.agent, reply.GetItem())
	for _, item := range []*webv1.ThreadItem{reads.page, reads.save} {
		if refs := item.GetReferences(); len(refs) != 1 || !proto.Equal(refs[0], ref) {
			t.Errorf("The stored references are %v, want the original file pointer.", refs)
		}
	}

	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET worktree_path = NULL WHERE id = $1", lead.agent)
		return err
	})
	replay, _, err := send(lead.agent, path, key)
	requireActionReply(t, err)
	if !proto.Equal(replay, reply) || len(f.agentCommands(t, lead, link.CommandPrompt)) != 1 {
		t.Fatal("The keyed replay did not return the original message and prompt.")
	}
	if _, _, err := send(lead.agent, path, actionKey(t)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("The missing checkout returned %v, want invalid_argument.", err)
	}
}
