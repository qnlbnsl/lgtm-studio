package agents

import (
	"bytes"
	"crypto/sha256"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// TestSendMessageWithAttachments covers a message with files. An idle agent's Prompt carries the
// attachments' records, with blank text and the longer lifetime, and the message's thread item
// carries them for the website while its text stays the owner's. A working agent's Steer carries
// them too. An attachment that a message already named, and more than ten, are refused.
func TestSendMessageWithAttachments(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		Migrations(), workflow.Migrations(), attachments.Migrations()), "The fixture could not add the Attachments schema.")
	lead := f.idleLead(t, f.connected)
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The fixture could not create its origin policy.")
	}
	server := httptest.NewServer(api.NewHandler(api.Options{
		Origins: origins, Sessions: f.service.sessions, Attachments: attachments.NewService(f.db, attachments.Limits{}),
	}))
	t.Cleanup(server.Close)
	files := lgtmv1connect.NewAttachmentServiceClient(server.Client(), server.URL)
	upload := func(name string, data []byte) string {
		t.Helper()
		created, err := callAction(t, f, files.CreateAttachment, &webv1.CreateAttachmentRequest{
			AgentId: lead.agent, Name: name, Size: uint64(len(data)),
		}, actionKey(t))
		requireActionReply(t, err)
		_, err = callAction(t, f, files.PutAttachmentPart, &webv1.PutAttachmentPartRequest{AttachmentId: created.GetAttachmentId(), Data: data})
		requireActionReply(t, err)
		return created.GetAttachmentId()
	}
	pdf := []byte("%PDF-1.7\nthe plan")
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR a picture")
	pdfID, pngID := upload("plan.pdf", pdf), upload("shot.png", png)

	sent, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: "", AttachmentIds: []string{pdfID, pngID},
	}, actionKey(t))
	requireActionReply(t, err)
	pdfSum, pngSum := sha256.Sum256(pdf), sha256.Sum256(png)
	wantLink := []*linkv1.MessageAttachment{
		{AttachmentId: pdfID, Name: "plan.pdf", MediaType: "application/pdf", Kind: linkv1.AttachmentKind_ATTACHMENT_KIND_FILE, Size: uint64(len(pdf)), Sha256: pdfSum[:]},
		{AttachmentId: pngID, Name: "shot.png", MediaType: "image/png", Kind: linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, Size: uint64(len(png)), Sha256: pngSum[:]},
	}
	prompt := f.messageCommand(t, lead, link.CommandPrompt, sent.GetItem())
	if prompt.GetPrompt().GetText() != "" || !sameAttachments(prompt.GetPrompt().GetAttachments(), wantLink) {
		t.Errorf("The Prompt of a message with files carries %q and %v, want blank text and both records.",
			prompt.GetPrompt().GetText(), prompt.GetPrompt().GetAttachments())
	}
	seconds := storetest.Scalar[int64](t, f.observer, `
SELECT extract(epoch FROM expires_at - created_at)::bigint FROM link_commands WHERE id = $1`, prompt.GetId())
	if lifetime := time.Duration(seconds) * time.Second; lifetime != 5*turnCommandTTL {
		t.Errorf("The Prompt of a message with files lives %v, want %v.", lifetime, 5*turnCommandTTL)
	}
	item, err := scanDetailedThreadItem(f.observer.QueryRow(t.Context(),
		"SELECT "+detailedThreadItemColumns+" FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, int64(sent.GetItem())))
	if err != nil {
		t.Fatalf("The message's thread item could not be read: %v", err)
	}
	wantThread := []*webv1.Attachment{
		{Id: pdfID, Name: "plan.pdf", Size: uint64(len(pdf)), MediaType: "application/pdf", Kind: webv1.AttachmentKind_ATTACHMENT_KIND_FILE},
		{Id: pngID, Name: "shot.png", Size: uint64(len(png)), MediaType: "image/png", Kind: webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE},
	}
	if item.GetText() != "" || len(item.GetAttachments()) != 2 || !proto.Equal(item.GetAttachments()[0], wantThread[0]) ||
		!proto.Equal(item.GetAttachments()[1], wantThread[1]) || len(item.GetReferences()) != 0 {
		t.Errorf("The message's thread item carries %q, %v and %v; want blank text and both records.",
			item.GetText(), item.GetAttachments(), item.GetReferences())
	}

	// The agent works now: a message that names a sent attachment is refused, and a new file steers.
	_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: "Again.", AttachmentIds: []string{pngID},
	}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "An attachment is not ready to send.")
	notes := []byte("more notes")
	notesID := upload("notes.txt", notes)
	steered, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: "And these notes.", AttachmentIds: []string{notesID},
	}, actionKey(t))
	requireActionReply(t, err)
	steer := f.messageCommand(t, lead, link.CommandSteer, steered.GetItem())
	if steer.GetSteer().GetText() != "And these notes." || len(steer.GetSteer().GetAttachments()) != 1 ||
		steer.GetSteer().GetAttachments()[0].GetAttachmentId() != notesID || steer.GetSteer().GetAttachments()[0].GetMediaType() != "text/plain" {
		t.Errorf("The Steer of a message with a file carries %v.", steer.GetSteer())
	}

	ids := make([]string, attachments.MessageCount+1)
	for i := range ids {
		ids[i] = recordsID(t)
	}
	_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: "Files.", AttachmentIds: ids}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeResourceExhausted, "The message holds too many files.")
	_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: " "}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeInvalidArgument, "The goal or message is invalid.")
}

// messageCommand decodes the Prompt or Steer of the agent that the message at the item queued.
func (f *actionsFixture) messageCommand(t *testing.T, lead reportLead, kind link.CommandKind, item uint64) *linkv1.Command {
	t.Helper()
	const query = `FROM link_commands WHERE machine_id = $1 AND action = $2 ORDER BY seq`
	ids := storetest.Rows[string](t, f.observer, "SELECT id "+query, lead.machine, string(kind))
	payloads := storetest.Rows[[]byte](t, f.observer, "SELECT payload "+query, lead.machine, string(kind))
	for i, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored command could not be decoded.")
		}
		prompt, steer := command.GetPrompt(), command.GetSteer()
		if (prompt.GetAgentId() == lead.agent && prompt.GetTurn() == item) || (steer.GetAgentId() == lead.agent && steer.GetItem() == item) {
			command.Id = ids[i]
			return command
		}
	}
	t.Fatalf("No %s command names the item %d.", kind, item)
	return nil
}

func sameAttachments(got, want []*linkv1.MessageAttachment) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !proto.Equal(got[i], want[i]) || !bytes.Equal(got[i].GetSha256(), want[i].GetSha256()) {
			return false
		}
	}
	return true
}
