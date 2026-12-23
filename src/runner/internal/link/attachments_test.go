package link

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
)

func linkAttachment(n int, size uint64) *linkv1.MessageAttachment {
	return &linkv1.MessageAttachment{
		AttachmentId: sprint5ID(600 + n), Name: "photo.png", MediaType: "image/png",
		Kind: linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE, Size: size, Sha256: bytes.Repeat([]byte{1}, 32),
	}
}

func attachedPrompt(n int, turn uint64, text string, files ...*linkv1.MessageAttachment) *linkv1.Command {
	cmd := scanCommand(n, 1, tNow.Add(10*time.Minute))
	cmd.Action = &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
		AgentId: testAgentID, StartId: testStartID, Turn: turn, Text: text, Attachments: files,
	}}
	return cmd
}

func attachedSteer(n int, turn, item uint64, text string, files ...*linkv1.MessageAttachment) *linkv1.Command {
	cmd := scanCommand(n, 1, tNow.Add(10*time.Minute))
	cmd.Action = &linkv1.Command_Steer{Steer: &linkv1.Steer{
		AgentId: testAgentID, StartId: testStartID, Turn: turn, Item: item, Text: text, Attachments: files,
	}}
	return cmd
}

// The link takes a Prompt or a Steer with at most 10 files of at most 100 MiB each and 200 MiB
// together, each with its identifier, name, type, kind and digest; with files its text may be blank
// (s2-extras-C2).
func TestMessageAttachmentBounds(t *testing.T) {
	t.Parallel()
	const mib = 1 << 20
	many := func(count int, size uint64) []*linkv1.MessageAttachment {
		var files []*linkv1.MessageAttachment
		for n := range count {
			files = append(files, linkAttachment(n, size))
		}
		return files
	}
	changed := func(change func(*linkv1.MessageAttachment)) *linkv1.MessageAttachment {
		file := linkAttachment(0, 10)
		change(file)
		return file
	}
	for _, valid := range []*linkv1.Command{
		attachedPrompt(1, 2, "", linkAttachment(0, 10)),
		attachedPrompt(1, 2, "Look.", many(10, 20*mib)...),
		attachedPrompt(1, 2, "Look.", linkAttachment(0, 100*mib), linkAttachment(1, 100*mib)),
		attachedSteer(1, 2, 3, " ", linkAttachment(0, 10)),
		attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) {
			f.Name, f.MediaType, f.Kind = strings.Repeat("n", 255), "text/plain; charset=utf-8", linkv1.AttachmentKind_ATTACHMENT_KIND_FILE
		})),
	} {
		if kind, err := runnerCommandKind(valid); err != nil || kind == 0 {
			t.Fatalf("the link refused a message with valid files: %v", err)
		}
	}
	for name, invalid := range map[string]*linkv1.Command{
		"blank text without files":   attachedPrompt(1, 2, " "),
		"blank steer without files":  attachedSteer(1, 2, 3, ""),
		"eleven files":               attachedPrompt(1, 2, "Look.", many(11, 10)...),
		"a file over 100 MiB":        attachedPrompt(1, 2, "Look.", linkAttachment(0, 100*mib+1)),
		"over 200 MiB together":      attachedPrompt(1, 2, "Look.", linkAttachment(0, 100*mib), linkAttachment(1, 100*mib), linkAttachment(2, 1)),
		"an empty file":              attachedPrompt(1, 2, "Look.", linkAttachment(0, 0)),
		"the same file twice":        attachedSteer(1, 2, 3, "Look.", linkAttachment(0, 10), linkAttachment(0, 10)),
		"a short digest":             attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Sha256 = f.Sha256[:31] })),
		"no kind":                    attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Kind = 0 })),
		"an unknown kind":            attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Kind = 3 })),
		"no name":                    attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Name = "" })),
		"a name of 256 bytes":        attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Name = strings.Repeat("n", 256) })),
		"a name with a slash":        attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Name = "../a.png" })),
		"a name with a control byte": attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.Name = "a\nb.png" })),
		"no type":                    attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.MediaType = "" })),
		"a type of 129 bytes":        attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) { f.MediaType = strings.Repeat("t", 129) })),
		"an identifier that is not a UUID": attachedPrompt(1, 2, "Look.", changed(func(f *linkv1.MessageAttachment) {
			f.AttachmentId = "attachment"
		})),
		"no file": attachedPrompt(1, 2, "Look.", nil),
	} {
		if _, err := runnerCommandKind(invalid); err != ErrInvalidCommand {
			t.Fatalf("the link took a message with %s", name)
		}
	}
}

// fakeAttachmentServer answers ReadAttachment.
type fakeAttachmentServer struct {
	linkv1connect.LinkServiceClient
	mu       sync.Mutex
	requests []*linkv1.ReadAttachmentRequest
	tokens   []string
	data     []byte
}

func (f *fakeAttachmentServer) ReadAttachment(_ context.Context, request *connect.Request[linkv1.ReadAttachmentRequest]) (*connect.Response[linkv1.ReadAttachmentResponse], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, proto.CloneOf(request.Msg))
	f.tokens = append(f.tokens, request.Header().Get(linkTokenHeader))
	return connect.NewResponse(&linkv1.ReadAttachmentResponse{Data: f.data, Size: 4 << 20}), nil
}

// ReadAttachment is a call beside the stream with its own client, whose read limit takes a part of
// 1 MiB; the caller refuses a larger part and a request that breaks a value rule (s2-extras-C2).
func TestReadAttachmentCall(t *testing.T) {
	// Serial. This case changes the shared newAttachmentLinkClient setting.
	fake := &fakeAttachmentServer{data: bytes.Repeat([]byte{7}, 1<<20)}
	previous, previousAttachments := newCallLinkClient, newAttachmentLinkClient
	newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
		return &fakeCallServer{}, nil, nil
	}
	newAttachmentLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) { return fake, nil, nil }
	t.Cleanup(func() { newCallLinkClient, newAttachmentLinkClient = previous, previousAttachments })
	calls := NewCalls()
	t.Cleanup(calls.bindRun(enroll.Server{}, sprint5ID(12), NewOutgoingFilter()))
	calls.setToken("token-1")

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	response, err := calls.ReadAttachment(ctx, testAgentID, testStartID, sprint5ID(601), 1<<20)
	if err != nil || len(response.GetData()) != 1<<20 || response.GetSize() != 4<<20 {
		t.Fatalf("a part of 1 MiB was not read: %v", err)
	}
	want := &linkv1.ReadAttachmentRequest{AgentId: testAgentID, StartId: testStartID, AttachmentId: sprint5ID(601), Offset: 1 << 20}
	if len(fake.requests) != 1 || !proto.Equal(fake.requests[0], want) || fake.tokens[0] != "token-1" {
		t.Fatalf("the server received %v with the token %v", fake.requests, fake.tokens)
	}

	fake.data = bytes.Repeat([]byte{7}, 1<<20+1)
	if _, err := calls.ReadAttachment(ctx, testAgentID, testStartID, sprint5ID(601), 0); !errors.Is(err, ErrCallRefused) {
		t.Fatalf("a part over 1 MiB was taken: %v", err)
	}
	for _, id := range [][3]string{{"agent", testStartID, sprint5ID(601)}, {testAgentID, testStartID, "attachment"}} {
		if _, err := calls.ReadAttachment(ctx, id[0], id[1], id[2], 0); !errors.Is(err, ErrCallRefused) {
			t.Fatalf("a request that breaks a value rule was sent: %v", err)
		}
	}
	if len(fake.requests) != 2 {
		t.Fatalf("the server received %d requests, want 2", len(fake.requests))
	}
}

// messageFixture is a command handler whose fetch waits for the test, and whose runner records the
// order of admission.
type messageFixture struct {
	*commandFixture
	mu       sync.Mutex
	admitted []string
	fetching chan string
	release  chan error
}

func newMessageFixture(t *testing.T) *messageFixture {
	t.Helper()
	folder, _ := newState(t)
	store := mustCreate(t, folder, StoreOptions{})
	f := &messageFixture{commandFixture: newCommandFixture(t, store, nil, nil, nil),
		fetching: make(chan string, 4), release: make(chan error, 4)}
	f.handler.filter = NewOutgoingFilter()
	f.handler.setRunnerCommands(runnerCommandOptions{
		admit: func(cmd *linkv1.Command, _ func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
			f.mu.Lock()
			f.admitted = append(f.admitted, cmd.GetId())
			f.mu.Unlock()
			return func(context.Context) (linkv1.CommandOutcome, error) { return commandDone, nil }, nil
		},
		fetch: func(ctx context.Context, cmd *linkv1.Command) error {
			f.fetching <- cmd.GetId()
			select {
			case err := <-f.release:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})
	return f
}

func (f *messageFixture) order() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.admitted...)
}

func (f *messageFixture) completion(t *testing.T, cmd *linkv1.Command, want linkv1.CommandOutcome) {
	t.Helper()
	select {
	case completion := <-f.handler.runnerCompletions():
		if completion.id != cmd.GetId() || completion.outcome != want || completion.err != nil {
			t.Fatalf("the runner finished %s with %v (%v), want %s with %v", completion.id, completion.outcome, completion.err, cmd.GetId(), want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not finish", cmd.GetId())
	}
}

func (f *messageFixture) fetchStarted(t *testing.T, cmd *linkv1.Command) {
	t.Helper()
	select {
	case id := <-f.fetching:
		if id != cmd.GetId() {
			t.Fatalf("the fetch of %s began, want %s", id, cmd.GetId())
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("the fetch of %s did not begin", cmd.GetId())
	}
}

// The runner fetches the files of a message before it hands the message to the agent supervisor, and a later
// message of the agent waits behind it. A failed fetch fails the message without a hand-over, and a
// cancellation of the message's own turn ends its fetch (s2-extras-C2).
func TestFetchBeforeHandOver(t *testing.T) {
	t.Parallel()
	t.Run("a message waits for its files and the next message waits for it", func(t *testing.T) {
		t.Parallel()
		f := newMessageFixture(t)
		prompt := attachedPrompt(11, 2, "Look.", linkAttachment(0, 10))
		steer := attachedSteer(12, 2, 3, "And then.")
		requireContinues(t, f.commandFixture, prompt)
		f.fetchStarted(t, prompt)
		requireContinues(t, f.commandFixture, steer)
		time.Sleep(50 * time.Millisecond)
		if got := f.order(); len(got) != 0 {
			t.Fatalf("the runner received %v before the files were fetched", got)
		}
		f.release <- nil
		f.completion(t, prompt, commandDone)
		f.completion(t, steer, commandDone)
		if got := f.order(); len(got) != 2 || got[0] != prompt.GetId() || got[1] != steer.GetId() {
			t.Fatalf("the runner received %v, want the prompt and then the steered message", got)
		}
	})

	t.Run("a failed fetch fails the message", func(t *testing.T) {
		t.Parallel()
		f := newMessageFixture(t)
		prompt := attachedPrompt(21, 2, "Look.", linkAttachment(0, 10))
		requireContinues(t, f.commandFixture, prompt)
		f.fetchStarted(t, prompt)
		f.release <- errors.New("fixture: the digest does not match")
		f.completion(t, prompt, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)
		if got := f.order(); len(got) != 0 {
			t.Fatalf("the runner received %v after a failed fetch", got)
		}
	})

	t.Run("a cancellation of the message's turn ends its fetch", func(t *testing.T) {
		t.Parallel()
		f := newMessageFixture(t)
		prompt := attachedPrompt(31, 2, "Look.", linkAttachment(0, 10))
		requireContinues(t, f.commandFixture, prompt)
		f.fetchStarted(t, prompt)
		cancel := scanCommand(32, 1, tNow.Add(2*time.Minute))
		cancel.Action = &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{AgentId: testAgentID, StartId: testStartID, Turn: 2}}
		requireContinues(t, f.commandFixture, cancel)
		f.reply(t, cancel, commandDone)
		f.completion(t, prompt, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED)
		if got := f.order(); len(got) != 0 {
			t.Fatalf("the runner received %v after the cancellation", got)
		}
	})
}
