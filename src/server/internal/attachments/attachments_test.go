package attachments

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestSniffAndMask covers the two rules that never trust the page: the type comes from the bytes,
// and the name is display text.
func TestSniffAndMask(t *testing.T) {
	t.Parallel()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	heic := append([]byte{0, 0, 0, 24}, []byte("ftypheic\x00\x00\x00\x00mif1heic")...)
	for _, tc := range []struct {
		name string
		head []byte
		want string
		kind webv1.AttachmentKind
	}{
		{"png", png, "image/png", webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE},
		{"jpeg", []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), "image/jpeg", webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE},
		{"gif", []byte("GIF89a\x01\x00\x01\x00"), "image/gif", webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), "image/webp", webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE},
		{"heic", heic, "image/heic", webv1.AttachmentKind_ATTACHMENT_KIND_FILE},
		{"html", []byte("<!DOCTYPE html><script>alert(1)</script>"), "text/html", webv1.AttachmentKind_ATTACHMENT_KIND_FILE},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "text/plain", webv1.AttachmentKind_ATTACHMENT_KIND_FILE},
		{"pdf", []byte("%PDF-1.7\n"), "application/pdf", webv1.AttachmentKind_ATTACHMENT_KIND_FILE},
		{"text", []byte("plain words"), "text/plain", webv1.AttachmentKind_ATTACHMENT_KIND_FILE},
	} {
		mediaType, kind := Sniff(tc.head)
		if mediaType != tc.want || kind != tc.kind {
			t.Errorf("The %s bytes sniffed as %q %v, want %q %v.", tc.name, mediaType, kind, tc.want, tc.kind)
		}
	}

	long := strings.Repeat("a", 254) + "é" // 256 bytes; the cut keeps the whole first 254.
	for _, tc := range []struct{ in, want string }{
		{"../../a.png", "a.png"},
		{`C:\Users\x\photo.jpg`, "photo.jpg"},
		{"tab\there\x00and\x7fbell", "tab_here_and_bell"},
		{long, strings.Repeat("a", 254)},
	} {
		if got, ok := MaskName(tc.in); !ok || got != tc.want {
			t.Errorf("MaskName(%q) = %q, %v; want %q.", tc.in, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"", "folder/", "\xff\xfe"} {
		if _, ok := MaskName(bad); ok {
			t.Errorf("MaskName(%q) accepted a name without a last element or with invalid bytes.", bad)
		}
	}
}

// TestUploadInParts covers an upload through the router: the request key, the parts in order, a
// repeated part, a part that does not match, a part over the read limit, the sniffed type, the
// digest and the read back in parts.
func TestUploadInParts(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	agent := f.agent(t)

	if _, err := call(t, "", f.client.CreateAttachment, &webv1.CreateAttachmentRequest{AgentId: agent, Name: "a.png", Size: 1}, "k-0"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("A call without a session returned %v, want unauthenticated.", connect.CodeOf(err))
	}
	if _, err := call(t, f.credential, f.client.CreateAttachment, &webv1.CreateAttachmentRequest{AgentId: agent, Name: "a.png", Size: 1}); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("CreateAttachment without a request key returned %v, want invalid_argument.", connect.CodeOf(err))
	}

	data := make([]byte, PartSize+100)
	copy(data, "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	if _, err := rand.Read(data[16:]); err != nil {
		t.Fatal(err)
	}
	resized := uint64(6 << 20)
	created, err := call(t, f.credential, f.client.CreateAttachment, &webv1.CreateAttachmentRequest{
		AgentId: agent, Name: "photos/../photo.png", Size: uint64(len(data)), DeclaredMediaType: "image/jpeg", ResizedFromBytes: &resized,
	}, "k-1")
	requireOK(t, err)
	if created.GetPartSize() != PartSize || !attachmentID.MatchString(created.GetAttachmentId()) {
		t.Fatalf("CreateAttachment answered %v, want an identifier and the part size %d.", created, PartSize)
	}
	again, err := call(t, f.credential, f.client.CreateAttachment, &webv1.CreateAttachmentRequest{
		AgentId: agent, Name: "photos/../photo.png", Size: uint64(len(data)), DeclaredMediaType: "image/jpeg", ResizedFromBytes: &resized,
	}, "k-1")
	requireOK(t, err)
	if again.GetAttachmentId() != created.GetAttachmentId() {
		t.Error("A repeated CreateAttachment with the same key made a second attachment.")
	}
	id := created.GetAttachmentId()
	put := func(offset uint64, part []byte) (*webv1.PutAttachmentPartResponse, error) {
		return call(t, f.credential, f.client.PutAttachmentPart, &webv1.PutAttachmentPartRequest{AttachmentId: id, Offset: offset, Data: part})
	}

	first, err := put(0, data[:PartSize])
	requireOK(t, err)
	if first.GetReceived() != PartSize || first.GetAttachment() != nil {
		t.Fatalf("The first part answered %v, want %d bytes received and no attachment yet.", first, PartSize)
	}
	repeated, err := put(0, data[:PartSize])
	requireOK(t, err)
	if repeated.GetReceived() != PartSize {
		t.Errorf("A repeated part answered %d bytes received, want the same reply %d.", repeated.GetReceived(), PartSize)
	}
	other := bytes.Clone(data[:PartSize])
	other[100] ^= 1
	_, err = put(0, other)
	requireRefusal(t, err, connect.CodeFailedPrecondition, "The part does not match the upload.")
	_, err = put(PartSize+10, data[PartSize+10:])
	requireRefusal(t, err, connect.CodeFailedPrecondition, "The part does not match the upload.")
	_, err = put(PartSize, append(bytes.Clone(data[PartSize:]), 0))
	requireRefusal(t, err, connect.CodeFailedPrecondition, "The part does not match the upload.")
	if _, err := put(PartSize, make([]byte, PartSize+1)); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("A part of more than 1 MiB returned %v, want invalid_argument.", connect.CodeOf(err))
	}
	if _, err := put(PartSize, make([]byte, 2*PartSize)); connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Errorf("A request above the read limit returned %v, want resource_exhausted.", connect.CodeOf(err))
	}

	last, err := put(PartSize, data[PartSize:])
	requireOK(t, err)
	attachment := last.GetAttachment()
	if last.GetReceived() != uint64(len(data)) || attachment == nil {
		t.Fatalf("The last part answered %v, want every byte and the attachment.", last)
	}
	want := &webv1.Attachment{Id: id, Name: "photo.png", Size: uint64(len(data)), MediaType: "image/png",
		Kind: webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, ResizedFromBytes: &resized}
	if attachment.String() != want.String() {
		t.Errorf("The finished attachment is %v, want %v.", attachment, want)
	}
	sum := sha256.Sum256(data)
	if stored := storetest.Scalar[[]byte](t, f.observer, "SELECT sha256 FROM attachments WHERE id = $1", id); !bytes.Equal(stored, sum[:]) {
		t.Error("The stored digest is not the SHA-256 digest of the uploaded bytes.")
	}

	read := func(offset uint64) (*webv1.ReadAttachmentPartResponse, error) {
		return call(t, f.credential, f.client.ReadAttachmentPart, &webv1.ReadAttachmentPartRequest{AttachmentId: id, Offset: offset})
	}
	var back []byte
	for offset := uint64(0); offset < uint64(len(data)); {
		part, err := read(offset)
		requireOK(t, err)
		if part.GetMediaType() != "image/png" || part.GetSize() != uint64(len(data)) || len(part.GetData()) == 0 || len(part.GetData()) > PartSize {
			t.Fatalf("A read part had %d bytes of type %q and size %d.", len(part.GetData()), part.GetMediaType(), part.GetSize())
		}
		back = append(back, part.GetData()...)
		offset += uint64(len(part.GetData()))
	}
	if !bytes.Equal(back, data) {
		t.Error("The parts read back are not the uploaded bytes.")
	}
	if end, err := read(uint64(len(data))); err != nil || len(end.GetData()) != 0 {
		t.Errorf("A read at the size returned %v, %v; want empty data.", end, err)
	}
	if _, err := read(uint64(len(data)) + 1); connect.CodeOf(err) != connect.CodeOutOfRange {
		t.Errorf("A read past the size returned %v, want out_of_range.", connect.CodeOf(err))
	}
}

// TestUploadLimits covers the limits that hold before and while the bytes arrive, and a file whose
// name and bytes try to pass as a picture.
func TestUploadLimits(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	agent := f.agent(t)
	keys := 0
	create := func(agentID, name string, size uint64) (*webv1.CreateAttachmentResponse, error) {
		keys++
		return call(t, f.credential, f.client.CreateAttachment, &webv1.CreateAttachmentRequest{AgentId: agentID, Name: name, Size: size},
			"limit-"+string(rune('a'+keys)))
	}

	html := []byte("<!DOCTYPE html><html><script>alert(1)</script></html>")
	created, err := create(agent, "../../a.png", uint64(len(html)))
	requireOK(t, err)
	done, err := call(t, f.credential, f.client.PutAttachmentPart, &webv1.PutAttachmentPartRequest{AttachmentId: created.GetAttachmentId(), Data: html})
	requireOK(t, err)
	if got := done.GetAttachment(); got.GetName() != "a.png" || got.GetMediaType() != "text/html" || got.GetKind() != webv1.AttachmentKind_ATTACHMENT_KIND_FILE {
		t.Errorf("An HTML file named ../../a.png was stored as %v, want a.png, text/html, a file.", got)
	}

	_, err = create(agent, "../big.mov", FileLimit+1)
	requireRefusal(t, err, connect.CodeInvalidArgument, "big.mov is larger than 100 MB")
	_, err = create(agent, "", 1)
	requireRefusal(t, err, connect.CodeInvalidArgument, "The request body is invalid.")
	_, err = create(agent, "a.txt", 0)
	requireRefusal(t, err, connect.CodeInvalidArgument, "The request body is invalid.")
	_, err = create(newID(t), "a.txt", 1)
	requireRefusal(t, err, connect.CodeNotFound, "The agent was not found.")

	// One agent holds at most 10 unsent attachments: the HTML file and nine more.
	for range MessageCount - 1 {
		_, err := create(agent, "a.txt", 1)
		requireOK(t, err)
	}
	_, err = create(agent, "a.txt", 1)
	requireRefusal(t, err, connect.CodeResourceExhausted, "The message holds too many files.")

	// One agent holds at most 200 MiB of unsent attachments.
	second := f.agent(t)
	for range 2 {
		_, err := create(second, "big.bin", FileLimit)
		requireOK(t, err)
	}
	_, err = create(second, "a.txt", 1)
	requireRefusal(t, err, connect.CodeResourceExhausted, "The message holds too many files.")
}

// TestMessageAttachments covers the attachments of a message in the caller's write, the machine's
// read of a sent attachment, and the sweep of unsent ones.
func TestMessageAttachments(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	agent, other := f.agent(t), f.agent(t)
	picture := f.upload(t, agent, "p.png", []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR picture"))
	file := f.upload(t, agent, "notes.pdf", []byte("%PDF-1.7\nnotes"))
	unfinished := f.create(t, agent, "half.txt", 10)
	foreign := f.upload(t, other, "o.txt", []byte("other agent"))

	ready := func(ids ...string) (Message, error) {
		var message Message
		err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			message, err = Ready(ctx, tx, agent, ids)
			return err
		})
		return message, err
	}
	for name, ids := range map[string][]string{
		"another agent's": {picture, foreign}, "an unfinished": {unfinished}, "a repeated": {picture, picture},
	} {
		if _, err := ready(ids...); !errors.Is(err, ErrNotReady) {
			t.Errorf("A message with %s attachment returned %v, want %q.", name, err, sentenceNotReady)
		}
	}
	if _, err := ready(make([]string, MessageCount+1)...); !errors.Is(err, ErrTooMany) {
		t.Errorf("A message with 11 attachments returned %v, want %q.", err, sentenceTooMany)
	}

	start := newID(t)
	var message Message
	err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		if message, err = Ready(ctx, tx, agent, []string{file, picture}); err != nil {
			return err
		}
		return MarkSent(ctx, tx, agent, start, 7, message.IDs)
	})
	requireOK(t, err)
	fileSum := sha256.Sum256([]byte("%PDF-1.7\nnotes"))
	if len(message.Link) != 2 || message.Link[0].GetAttachmentId() != file || message.Link[0].GetName() != "notes.pdf" ||
		message.Link[0].GetMediaType() != "application/pdf" || message.Link[0].GetKind() != linkv1.AttachmentKind_ATTACHMENT_KIND_FILE ||
		!bytes.Equal(message.Link[0].GetSha256(), fileSum[:]) || message.Link[1].GetKind() != linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE {
		t.Errorf("The records of the message are %v, want the PDF file and then the picture.", message.Link)
	}
	if len(message.Thread) != 2 || message.Thread[1].GetKind() != webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE {
		t.Errorf("The thread's records of the message are %v.", message.Thread)
	}
	if _, err := ready(picture); !errors.Is(err, ErrNotReady) {
		t.Errorf("A second message naming a sent attachment returned %v, want %q.", err, sentenceNotReady)
	}

	machineRead := func(startID, id string, offset uint64) (*linkv1.ReadAttachmentResponse, error) {
		var reply *linkv1.ReadAttachmentResponse
		var refusal error
		err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			reply, refusal = f.service.ReadForMachine(ctx, tx, f.machine, &linkv1.ReadAttachmentRequest{
				AgentId: agent, StartId: startID, AttachmentId: id, Offset: offset,
			})
			return nil
		})
		requireOK(t, err)
		return reply, refusal
	}
	if reply, err := machineRead(start, file, 0); err != nil || string(reply.GetData()) != "%PDF-1.7\nnotes" || reply.GetSize() != 14 {
		t.Errorf("The machine's read of a sent file returned %v, %v.", reply, err)
	}
	if reply, err := machineRead(start, file, 9); err != nil || string(reply.GetData()) != "notes" {
		t.Errorf("The machine's read from an offset returned %v, %v.", reply, err)
	}
	if _, err := machineRead(start, file, 15); connect.CodeOf(err) != connect.CodeOutOfRange {
		t.Errorf("The machine's read past the size returned %v, want out_of_range.", connect.CodeOf(err))
	}
	if _, err := machineRead(newID(t), file, 0); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("The machine's read for another start returned %v, want not_found.", connect.CodeOf(err))
	}
	if _, err := machineRead(start, unfinished, 0); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("The machine's read of an unsent attachment returned %v, want not_found.", connect.CodeOf(err))
	}

	// The sweep deletes unsent attachments older than their lifetime, with their parts.
	young := f.upload(t, agent, "young.txt", []byte("young"))
	storetest.Exec(t, f.observer, "UPDATE attachments SET created_at = created_at - interval '2 hours' WHERE id <> $1", young)
	deleted, err := f.service.Sweep(t.Context())
	requireOK(t, err)
	if deleted != 2 {
		t.Errorf("The sweep deleted %d attachments, want the unfinished and the other agent's.", deleted)
	}
	remaining := storetest.Rows[string](t, f.observer, "SELECT id FROM attachments ORDER BY id")
	for _, id := range []string{picture, file, young} {
		if !contains(remaining, id) {
			t.Errorf("The sweep deleted %s, which was sent or young.", id)
		}
	}
	if parts := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM attachment_parts WHERE attachment_id = $1", foreign); parts != 0 {
		t.Errorf("The swept attachment kept %d parts.", parts)
	}
}

type fixture struct {
	store      *store.Store
	service    *Service
	observer   *pgx.Conn
	client     lgtmv1connect.AttachmentServiceClient
	credential string
	machine    string
	keys       int
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	config := storetest.NewDatabase(t, "attachments_fixture")
	s, err := store.Open(t.Context(), config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the fixture store failed: %v", err)
	}
	t.Cleanup(s.Close)
	observer, err := pgx.ConnectConfig(t.Context(), config.ConnConfig.Copy())
	if err != nil {
		t.Fatal("The fixture observer could not connect.")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = observer.Close(ctx)
	})
	// The Agents part's table, reduced to what this part reads.
	storetest.Exec(t, observer, "CREATE TABLE agents (id text PRIMARY KEY, machine_id text NOT NULL)")
	if err := s.Migrate(t.Context(), auth.Migrations(), Migrations()); err != nil {
		t.Fatalf("Applying the migrations failed: %v", err)
	}
	sessions := auth.NewSessions(s, auth.Password{})
	credential, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal("The fixture could not issue a session.")
	}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The fixture could not create its origin policy.")
	}
	service := NewService(s, Limits{Unsent: time.Hour})
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Attachments: service}))
	t.Cleanup(server.Close)
	return &fixture{
		store: s, service: service, observer: observer, credential: credential, machine: newID(t),
		client: lgtmv1connect.NewAttachmentServiceClient(server.Client(), server.URL),
	}
}

func (f *fixture) agent(t *testing.T) string {
	t.Helper()
	id := newID(t)
	storetest.Exec(t, f.observer, "INSERT INTO agents (id, machine_id) VALUES ($1, $2)", id, f.machine)
	return id
}

func (f *fixture) create(t *testing.T, agent, name string, size int) string {
	t.Helper()
	f.keys++
	created, err := call(t, f.credential, f.client.CreateAttachment, &webv1.CreateAttachmentRequest{
		AgentId: agent, Name: name, Size: uint64(size),
	}, "create-"+newID(t))
	requireOK(t, err)
	return created.GetAttachmentId()
}

func (f *fixture) upload(t *testing.T, agent, name string, data []byte) string {
	t.Helper()
	id := f.create(t, agent, name, len(data))
	done, err := call(t, f.credential, f.client.PutAttachmentPart, &webv1.PutAttachmentPartRequest{AttachmentId: id, Data: data})
	requireOK(t, err)
	if done.GetAttachment() == nil {
		t.Fatal("A one-part upload did not finish.")
	}
	return id
}

func call[Req, Res any](t *testing.T, credential string, method func(context.Context, *connect.Request[Req]) (*connect.Response[Res], error), msg *Req, keys ...string) (*Res, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
	defer cancel()
	req := connect.NewRequest(msg)
	if credential != "" {
		req.Header().Add("Cookie", (&http.Cookie{Name: auth.CookieName, Value: credential}).String())
	}
	for _, key := range keys {
		req.Header().Add(store.RequestKeyHeader, key)
	}
	res, err := method(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("The call failed: %v", err)
	}
}

func requireRefusal(t *testing.T, err error, code connect.Code, sentence string) {
	t.Helper()
	var refusal *connect.Error
	if !errors.As(err, &refusal) || refusal.Code() != code || refusal.Message() != sentence {
		t.Errorf("The call returned %v, want %v %q.", err, code, sentence)
	}
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
