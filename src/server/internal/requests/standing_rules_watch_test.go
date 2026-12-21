package requests

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestWatchAndRemoveStandingRule(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	lead := f.agent(t, "", levelAsk)
	sessions := auth.NewSessions(f.db, auth.Password{})
	credential, err := sessions.Issue(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	follower, err := store.StartFollowerWithLifetime(t.Context(), t.Context(), f.db, func(error) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(follower.Close)
	service := NewService(f.db, sessions, f.registry, f.commands, follower, t.Context())
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: sessions, Requests: service}))
	t.Cleanup(peer.Close)
	client := lgtmv1connect.NewRequestServiceClient(peer.Client(), peer.URL)
	ctx, cancel := context.WithTimeout(t.Context(), storetest.ObservationTimeout)
	defer cancel()
	signIn := func(header http.Header) {
		header.Set("Cookie", (&http.Cookie{Name: auth.CookieName, Value: credential}).String())
	}
	watch := func(project string) *connect.ServerStreamForClient[webv1.WatchRulesResponse] {
		t.Helper()
		req := connect.NewRequest(&webv1.WatchRulesRequest{ProjectId: project})
		signIn(req.Header())
		stream, err := client.WatchRules(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = stream.Close() })
		return stream
	}
	next := func(stream *connect.ServerStreamForClient[webv1.WatchRulesResponse]) *webv1.WatchRulesResponse {
		t.Helper()
		if !stream.Receive() {
			t.Fatalf("The rules watch sent no response: %v.", stream.Err())
		}
		return stream.Msg()
	}
	remove := func(project, ruleID, key string) {
		t.Helper()
		req := connect.NewRequest(&webv1.RemoveRuleRequest{ProjectId: project, RuleId: ruleID})
		signIn(req.Header())
		req.Header().Set(store.RequestKeyHeader, key)
		if _, err := client.RemoveRule(ctx, req); err != nil {
			t.Fatal(err)
		}
	}

	stream := watch(f.project)
	if all := next(stream).GetAll(); all == nil || len(all.GetRules()) != 0 {
		t.Fatalf("The new project has rules: %v.", all)
	}
	const commandText = "go test ./example"
	first := f.ask(t, lead, 1, command(commandText))
	made := f.answer(t, "make-rule", first, allow(1)).GetRule()
	saved := next(stream).GetSaved()
	if saved == nil || saved.GetCreatedAt() == nil || saved.GetMatch().GetCommand() != commandText || !proto.Equal(saved, made) {
		t.Fatalf("The rules watch saved %v, want the rule %v.", saved, made)
	}
	other := newID(t)
	if all := next(watch(other)).GetAll(); all == nil || len(all.GetRules()) != 0 {
		t.Fatalf("The other project's snapshot has rules: %v.", all)
	}
	remove(other, made.GetId(), "remove-other")
	matched := f.ask(t, lead, 1, command(commandText))
	f.requireClosed(t, matched, webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE)
	previous := f.request(t, matched)

	remove(f.project, made.GetId(), "remove-rule")
	if got := next(stream).GetRemovedId(); got != made.GetId() {
		t.Fatalf("The rules watch removed %q, want %q.", got, made.GetId())
	}
	if all := next(watch(f.project)).GetAll(); all == nil || len(all.GetRules()) != 0 {
		t.Fatalf("The renewed snapshot has rules after removal: %v.", all)
	}
	if after := f.request(t, matched); !proto.Equal(previous, after) {
		t.Fatalf("Removal changed an answered request from %v to %v.", previous, after)
	}
	fresh := f.ask(t, lead, 1, command(commandText))
	f.requireOpen(t, fresh)

	remade := f.answer(t, "remake-rule", fresh, allow(1)).GetRule()
	if saved := next(stream).GetSaved(); saved == nil || saved.GetId() == made.GetId() || !proto.Equal(saved, remade) {
		t.Fatalf("The remade rule is %v after removal of %v.", saved, made)
	}
	remove(f.project, made.GetId(), "remove-rule")
	f.requireClosed(t, f.ask(t, lead, 1, command(commandText)), webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE)
}
