package link

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/enroll"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// fakeCallServer answers the calls beside the stream. answer returns the error of the n-th
// request, counted from zero, or nil for a reply.
type fakeCallServer struct {
	linkv1connect.LinkServiceClient
	mu     sync.Mutex
	tokens []string
	starts []*linkv1.GetStartInstructionsRequest
	tools  []*linkv1.CallToolRequest
	answer func(n int) error
}

// A connected run also looks for native sessions on its own clock.
func (*fakeCallServer) ListSessionBackupTargets(context.Context, *connect.Request[linkv1.ListSessionBackupTargetsRequest]) (*connect.Response[linkv1.ListSessionBackupTargetsResponse], error) {
	return connect.NewResponse(&linkv1.ListSessionBackupTargetsResponse{}), nil
}

func (f *fakeCallServer) record(header string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := len(f.tokens)
	f.tokens = append(f.tokens, header)
	if f.answer == nil {
		return nil
	}
	return f.answer(n)
}

func (f *fakeCallServer) GetStartInstructions(_ context.Context, request *connect.Request[linkv1.GetStartInstructionsRequest]) (*connect.Response[linkv1.GetStartInstructionsResponse], error) {
	f.mu.Lock()
	f.starts = append(f.starts, proto.CloneOf(request.Msg))
	f.mu.Unlock()
	if err := f.record(request.Header().Get(linkTokenHeader)); err != nil {
		return nil, err
	}
	return connect.NewResponse(&linkv1.GetStartInstructionsResponse{Text: "You are a builder."}), nil
}

func (f *fakeCallServer) CallTool(_ context.Context, request *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
	f.mu.Lock()
	f.tools = append(f.tools, proto.CloneOf(request.Msg))
	f.mu.Unlock()
	if err := f.record(request.Header().Get(linkTokenHeader)); err != nil {
		return nil, err
	}
	return connect.NewResponse(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StopWorker{
		StopWorker: &linkv1.StopWorkerResult{},
	}}), nil
}

func (f *fakeCallServer) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.tokens...)
}

// boundCalls binds a caller to the fake for one run, as Run does.
func boundCalls(t *testing.T, fake *fakeCallServer, filter *OutgoingFilter) (*Calls, string) {
	t.Helper()
	previous := newCallLinkClient
	newCallLinkClient = func(enroll.Server) (linkv1connect.LinkServiceClient, func(), error) { return fake, nil, nil }
	t.Cleanup(func() { newCallLinkClient = previous })
	calls := NewCalls()
	run := sprint5ID(12)
	t.Cleanup(calls.bindRun(enroll.Server{}, run, filter))
	return calls, run
}

func stopWorkerCall() *linkv1.CallToolRequest {
	return &linkv1.CallToolRequest{AgentId: sprint5ID(20), StartId: sprint5ID(21), Tool: &linkv1.CallToolRequest_StopWorker{
		StopWorker: &linkv1.StopWorkerRequest{WorkerId: sprint5ID(22)},
	}}
}

// A call waits for the Welcome of a current stream, and presents its token.
func TestCallsWaitForTheCurrentStream(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &fakeCallServer{}
		calls, _ := boundCalls(t, fake, nil)
		done := make(chan error, 1)
		var text string
		go func() {
			var err error
			text, err = calls.GetStartInstructions(t.Context(), sprint5ID(20), sprint5ID(21))
			done <- err
		}()
		synctest.Wait()
		if len(fake.seen()) != 0 {
			t.Fatal("a call was sent before any stream was current")
		}
		calls.setToken("token-one")
		if err := <-done; err != nil || text != "You are a builder." {
			t.Fatalf("instructions %q, error %v", text, err)
		}
		if got := fake.seen(); len(got) != 1 || got[0] != "token-one" {
			t.Fatalf("tokens presented %q, want the current stream's", got)
		}
		if start := fake.starts[0]; start.GetAgentId() != sprint5ID(20) || start.GetStartId() != sprint5ID(21) {
			t.Fatalf("request %v names another start", start)
		}
	})
}

// After `unauthenticated` the caller waits for the next stream's token, and `unavailable` is
// tried again with the same call identifier and this run's identifier.
func TestCallsRetryUnauthenticatedAndUnavailable(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &fakeCallServer{answer: func(n int) error {
			switch n {
			case 0:
				return connect.NewError(connect.CodeUnauthenticated, errors.New("old token"))
			case 1:
				return connect.NewError(connect.CodeUnavailable, errors.New("start not applied"))
			}
			return nil
		}}
		calls, run := boundCalls(t, fake, nil)
		calls.setToken("token-old")
		done := make(chan error, 1)
		go func() {
			_, err := calls.CallTool(t.Context(), stopWorkerCall())
			done <- err
		}()
		synctest.Wait()
		if got := fake.seen(); len(got) != 1 {
			t.Fatalf("the caller sent %d calls after unauthenticated without a new stream", len(got))
		}
		calls.setToken("token-new")
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if got := fake.seen(); len(got) != 3 || got[0] != "token-old" || got[1] != "token-new" || got[2] != "token-new" {
			t.Fatalf("tokens presented %q", got)
		}
		first := fake.tools[0]
		if first.GetRunId() != run || !validLinkCommandID(first.GetCallId()) || first.GetCallId()[14] != '7' {
			t.Fatalf("call %v lacks this run or a version 7 call identifier", first)
		}
		for _, again := range fake.tools[1:] {
			if again.GetCallId() != first.GetCallId() {
				t.Fatal("a repeated call changed its call identifier")
			}
		}
	})
}

// A final code ends the call at once and keeps the server's code.
func TestCallsStopOnAFinalCode(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &fakeCallServer{answer: func(int) error {
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("not the current start"))
		}}
		calls, _ := boundCalls(t, fake, nil)
		calls.setToken("token-one")
		_, err := calls.GetStartInstructions(t.Context(), sprint5ID(20), sprint5ID(21))
		if !errors.Is(err, ErrCallRefused) || connect.CodeOf(err) != connect.CodeFailedPrecondition || len(fake.seen()) != 1 {
			t.Fatalf("error %v after %d calls, want one refused call", err, len(fake.seen()))
		}
	})
}

// A tool call that stays unavailable gives up after 30 seconds.
func TestCallToolGivesUpAfterThirtySeconds(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &fakeCallServer{answer: func(int) error {
			return connect.NewError(connect.CodeUnavailable, errors.New("database"))
		}}
		calls, _ := boundCalls(t, fake, nil)
		calls.setToken("token-one")
		began := time.Now()
		_, err := calls.CallTool(t.Context(), stopWorkerCall())
		if !errors.Is(err, ErrCallUnavailable) || time.Since(began) != toolCallBudget || len(fake.seen()) < 2 {
			t.Fatalf("error %v after %v and %d tries", err, time.Since(began), len(fake.seen()))
		}
	})
}

// A tool call that holds a known secret never leaves the machine.
func TestCallToolKeepsSecretsOnTheMachine(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	synctest.Test(t, func(t *testing.T) {
		fake := &fakeCallServer{}
		filter := NewOutgoingFilter()
		filter.AddSecrets(sprint5ScreeningValue)
		calls, _ := boundCalls(t, fake, filter)
		calls.setToken("token-one")
		request := &linkv1.CallToolRequest{AgentId: sprint5ID(20), StartId: sprint5ID(21), Tool: &linkv1.CallToolRequest_StartWorker{
			StartWorker: &linkv1.StartWorkerRequest{Task: "use " + sprint5ScreeningValue, Harness: "claude"},
		}}
		_, err := calls.CallTool(t.Context(), request)
		if !errors.Is(err, ErrCallRefused) || len(fake.seen()) != 0 {
			t.Fatalf("error %v after %d calls, want a refusal before sending", err, len(fake.seen()))
		}
	})
}

func TestBrowserToolDoesNotRetryALostReply(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	fake := &fakeCallServer{answer: func(n int) error {
		if n == 0 {
			return connect.NewError(connect.CodeUnavailable, errors.New("lost reply"))
		}
		return nil
	}}
	calls, _ := boundCalls(t, fake, nil)
	calls.setToken("token")
	req := stopWorkerCall()
	req.Tool = &linkv1.CallToolRequest_BrowserTab{BrowserTab: &webv1.BrowserCommand{Action: "click", Selector: "ref:0123456789abcdef0123456789abcdef"}}
	if _, err := calls.CallTool(t.Context(), req); err == nil || len(fake.seen()) != 1 {
		t.Fatalf("attempts = %d, error = %v", len(fake.seen()), err)
	}
}

func TestCallToolScreensStyleAttributes(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	fake := &fakeCallServer{}
	filter := NewOutgoingFilter()
	filter.AddSecrets(sprint5ScreeningValue)
	calls, _ := boundCalls(t, fake, filter)
	calls.setToken("token")
	request := stopWorkerCall()
	preview := &linkv1.ReadDesignRecordRequest{Kind: "preview"}
	request.Tool = &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: preview}
	for _, attrs := range []map[string]string{{"data-theme": sprint5ScreeningValue}, {sprint5ScreeningValue: "dark"}} {
		preview.StyleAttributes = attrs
		if _, err := calls.CallTool(t.Context(), request); !errors.Is(err, ErrCallRefused) || len(fake.seen()) != 0 {
			t.Fatalf("failed to screen attributes: %v", err)
		}
	}
	preview.StyleAttributes = map[string]string{"data-theme": "dark", "data-density": "regular"}
	if _, err := calls.CallTool(t.Context(), request); err != nil || len(fake.seen()) != 1 || fake.tools[0].GetReadDesignRecord().GetStyleAttributes()["data-theme"] != "dark" {
		t.Fatalf("valid style attributes did not reach the server: %v", err)
	}
}

func TestPreviewLostReply(t *testing.T) {
	// Serial. This case changes the shared newCallLinkClient setting.
	for _, tc := range []struct {
		name     string
		clicks   []string
		attempts int
	}{
		{"click", []string{"button"}, 1},
		{"read", nil, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the shared newCallLinkClient setting.
			fake := &fakeCallServer{answer: func(n int) error {
				if n == 0 {
					return connect.NewError(connect.CodeUnavailable, errors.New("lost reply"))
				}
				return nil
			}}
			calls, _ := boundCalls(t, fake, nil)
			calls.setToken("token")
			req := stopWorkerCall()
			req.Tool = &linkv1.CallToolRequest_ReadDesignRecord{ReadDesignRecord: &linkv1.ReadDesignRecordRequest{Kind: "preview", Clicks: tc.clicks}}
			_, err := calls.CallTool(t.Context(), req)
			if len(fake.seen()) != tc.attempts || (tc.attempts == 1 && !errors.Is(err, ErrCallRefused)) || (tc.attempts == 2 && err != nil) {
				t.Fatalf("attempts = %d, error = %v", len(fake.seen()), err)
			}
		})
	}
}
