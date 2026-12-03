package linktest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const (
	attachmentPartBytes = 1 << 20
	attachmentFileBytes = 100 * attachmentPartBytes
)

// attachmentFaults maps an upload identifier to whether its first returned part was changed.
// The hook runs after the server answered the authenticated read and before the client gets it.
var attachmentFaults sync.Map

func (r *relay) ReadAttachment(ctx context.Context, call *connect.Request[linkv1.ReadAttachmentRequest]) (*connect.Response[linkv1.ReadAttachmentResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := r.upstream.ReadAttachment(ctx, forward)
	if err != nil {
		return nil, err
	}
	if fault, ok := attachmentFaults.Load(call.Msg.GetAttachmentId()); ok && call.Msg.GetOffset() == 0 && len(reply.Msg.Data) > 0 {
		reply.Msg.Data[0] ^= 1
		fault.(*atomic.Bool).Store(true)
	}
	return connect.NewResponse(reply.Msg), nil
}

type stageTwoAttachmentFixture struct {
	*sprintSevenFixture
	files lgtmv1connect.AttachmentServiceClient
}

func newStageTwoAttachmentFixture(t *testing.T) *stageTwoAttachmentFixture {
	t.Helper()
	f := newSprintSevenFixture(t, lifecycleOptions{})
	return &stageTwoAttachmentFixture{
		sprintSevenFixture: f,
		files:              lgtmv1connect.NewAttachmentServiceClient(f.server.HTTPClient, f.server.URL),
	}
}

type stageTwoAttachmentFile struct {
	name, declared string
	mediaType, ext string
	kind           webv1.AttachmentKind
	data           []byte
	resizedFrom    *uint64
}

func (f *stageTwoAttachmentFixture) createUpload(t *testing.T, agent, name, declared string, size uint64, resizedFrom *uint64) (string, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.CreateAttachmentRequest{
		AgentId: agent, Name: name, DeclaredMediaType: declared, Size: size, ResizedFromBytes: resizedFrom,
	})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	res, err := f.files.CreateAttachment(t.Context(), req)
	if err != nil {
		return "", err
	}
	if res.Msg.GetAttachmentId() == "" || res.Msg.GetPartSize() != attachmentPartBytes {
		t.Fatalf("CreateAttachment returned %v, want an identifier and a part size of %d bytes.", res.Msg, attachmentPartBytes)
	}
	return res.Msg.GetAttachmentId(), nil
}

func (f *stageTwoAttachmentFixture) putPart(t *testing.T, id string, offset uint64, data []byte) (*webv1.PutAttachmentPartResponse, error) {
	t.Helper()
	res, err := f.files.PutAttachmentPart(t.Context(), connect.NewRequest(&webv1.PutAttachmentPartRequest{
		AttachmentId: id, Offset: offset, Data: data,
	}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (f *stageTwoAttachmentFixture) upload(t *testing.T, agent string, file stageTwoAttachmentFile) *webv1.Attachment {
	t.Helper()
	id, err := f.createUpload(t, agent, file.name, file.declared, uint64(len(file.data)), file.resizedFrom)
	if err != nil {
		t.Fatalf("The server refused the upload of %q: %v.", file.name, err)
	}
	var part *webv1.PutAttachmentPartResponse
	for offset := 0; offset < len(file.data); offset += attachmentPartBytes {
		end := min(offset+attachmentPartBytes, len(file.data))
		part, err = f.putPart(t, id, uint64(offset), file.data[offset:end])
		if err != nil || part.GetReceived() != uint64(end) {
			t.Fatalf("The server did not store %q through offset %d: %v (%v).", file.name, end, part, err)
		}
	}
	if part.GetAttachment().GetId() != id {
		t.Fatalf("The server did not finish the upload of %q.", file.name)
	}
	return part.GetAttachment()
}

func (f *stageTwoAttachmentFixture) sendFiles(t *testing.T, agent, text string, ids ...string) (*webv1.SendMessageResponse, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: agent, Text: text, AttachmentIds: ids})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	res, err := f.agents.SendMessage(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (f *stageTwoAttachmentFixture) readPart(t *testing.T, id string, offset uint64) (*webv1.ReadAttachmentPartResponse, error) {
	t.Helper()
	res, err := f.files.ReadAttachmentPart(t.Context(), connect.NewRequest(&webv1.ReadAttachmentPartRequest{AttachmentId: id, Offset: offset}))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

type stageTwoAttachmentBlock struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Media string `json:"mimeType"`
	Image []byte `json:"data"`
}

func attachmentPrompt(t *testing.T, frame sprintSixFrame) []stageTwoAttachmentBlock {
	t.Helper()
	var params struct {
		Prompt []stageTwoAttachmentBlock `json:"prompt"`
	}
	if err := json.Unmarshal(frame.Params, &params); err != nil {
		t.Errorf("Could not read the stand-in's prompt blocks: %v.", err)
	}
	return params.Prompt
}

func checkAttachmentDiskFile(t *testing.T, path string, data []byte) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("The staged file %q is missing or has the wrong mode: %v (%v).", path, info, err)
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("Could not read the staged file %q: %v.", path, err)
		return
	}
	if len(got) != len(data) || sha256.Sum256(got) != sha256.Sum256(data) {
		t.Errorf("The staged file %q differs from the upload in size or digest.", path)
	}
}
