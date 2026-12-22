package requests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestRequestRoutes calls RequestService through the router: the session guard, the request key,
// the watch of requests with its snapshot and the change that an answer makes, the refusal of an
// answer to a closed request, and the settings with their watch.
func TestRequestRoutes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	open := f.ask(t, lead, 1, command("go test ./src/x"))

	sessions := auth.NewSessions(f.db, auth.Password{})
	credential, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal("The route fixture could not issue a session.")
	}
	follower, err := store.StartFollowerWithLifetime(t.Context(), t.Context(), f.db, func(error) {})
	if err != nil {
		t.Fatalf("The route fixture could not follow the feed: %v", err)
	}
	t.Cleanup(follower.Close)
	service := NewService(f.db, sessions, f.registry, f.commands, follower, t.Context())
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The route fixture could not create its origin policy.")
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Requests: service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewRequestServiceClient(server.Client(), server.URL)
	request := func(signedIn bool, keys ...string) (context.Context, http.Header) {
		header := http.Header{}
		if signedIn {
			header.Add("Cookie", (&http.Cookie{Name: auth.CookieName, Value: credential}).String())
		}
		for _, key := range keys {
			header.Add(store.RequestKeyHeader, key)
		}
		ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
		t.Cleanup(cancel)
		return ctx, header
	}
	answer := func(signedIn bool, keys ...string) (*webv1.AnswerRequestResponse, error) {
		ctx, header := request(signedIn, keys...)
		req := connect.NewRequest(&webv1.AnswerRequestRequest{RequestId: open,
			Answer: &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_ALLOW}})
		for name, values := range header {
			req.Header()[name] = values
		}
		res, err := client.AnswerRequest(ctx, req)
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	if _, err := answer(false, "unsigned"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Errorf("An answer without a session returned %v, want unauthenticated.", connect.CodeOf(err))
	}
	if _, err := answer(true); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("An answer without a request key returned %v, want invalid_argument.", connect.CodeOf(err))
	}

	// The watch sends the open request, then the change that the answer makes.
	ctx, header := request(true)
	watchReq := connect.NewRequest(&webv1.WatchRequestsRequest{})
	for name, values := range header {
		watchReq.Header()[name] = values
	}
	stream, err := client.WatchRequests(ctx, watchReq)
	if err != nil {
		t.Fatalf("The watch of requests did not open: %v", err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if !stream.Receive() {
		t.Fatalf("The watch of requests sent no snapshot: %v", stream.Err())
	}
	all := stream.Msg().GetAll().GetRequests()
	if len(all) != 1 || all[0].GetId() != open || all[0].GetState() != webv1.RequestState_REQUEST_STATE_OPEN {
		t.Fatalf("The snapshot holds %v.", all)
	}
	answered, err := answer(true, "route-answer")
	if err != nil || answered.GetRequest().GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED {
		t.Fatalf("The routed answer returned %v: %v.", answered, err)
	}
	if !stream.Receive() {
		t.Fatalf("The watch of requests sent no change: %v", stream.Err())
	}
	if saved := stream.Msg().GetSaved(); saved.GetId() != open || saved.GetState() != webv1.RequestState_REQUEST_STATE_CLOSED {
		t.Errorf("The watch sent %v after the answer.", stream.Msg())
	}
	_, err = answer(true, "route-again")
	if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), errNotWaiting.Error()) {
		t.Errorf("An answer to a closed request returned %v.", err)
	}

	// The settings are set through the router, and their watch sends them.
	ctx, header = request(true, "route-settings")
	setReq := connect.NewRequest(&webv1.SetPermissionSettingsRequest{Settings: &webv1.PermissionSettings{
		LeadLevel: levelAsk, WorkerLevel: levelReadOnly, RulesAnswer: false,
	}})
	for name, values := range header {
		setReq.Header()[name] = values
	}
	if _, err := client.SetPermissionSettings(ctx, setReq); err != nil {
		t.Fatalf("The settings were refused through the router: %v", err)
	}
	ctx, header = request(true)
	settingsReq := connect.NewRequest(&webv1.WatchPermissionSettingsRequest{})
	for name, values := range header {
		settingsReq.Header()[name] = values
	}
	settings, err := client.WatchPermissionSettings(ctx, settingsReq)
	if err != nil {
		t.Fatalf("The watch of the settings did not open: %v", err)
	}
	t.Cleanup(func() { _ = settings.Close() })
	if !settings.Receive() {
		t.Fatalf("The watch of the settings sent no snapshot: %v", settings.Err())
	}
	if got := settings.Msg().GetAll().GetSettings(); len(got) != 1 || got[0].GetWorkerLevel() != levelReadOnly || got[0].GetRulesAnswer() {
		t.Errorf("The watch of the settings sent %v.", got)
	}
}
