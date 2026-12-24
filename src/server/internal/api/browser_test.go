package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func browserRequest(agent, start, call string) *linkv1.CallToolRequest {
	return &linkv1.CallToolRequest{AgentId: agent, StartId: start, CallId: call,
		Tool: &linkv1.CallToolRequest_BrowserTab{BrowserTab: &webv1.BrowserCommand{Action: "read"}}}
}

func TestBrowserRequiresOwnerAndLiveAgent(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "browser.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE agents (id text, start_id text, role text, state text, chat_retired boolean);
INSERT INTO agents VALUES ('chat', 'current', 'project_chat', 'idle', false), ('retired', 'old', 'repository_chat', 'idle', true),
 ('global', 'other', 'global_chat', 'working', false), ('lead','start','lead','working',false), ('team','start','team_lead','working',false), ('stopped', 'past', 'lead', 'stopped', false)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	s := NewBrowserService(db, leadsOnly)
	open := func(ctx context.Context, agent string) error {
		_, err := s.OpenBrowser(ctx, connect.NewRequest(&webv1.OpenBrowserRequest{AgentId: agent}))
		return err
	}
	if err := open(t.Context(), "chat"); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("an anonymous call returned %v", err)
	}
	ctx := withVerifier(t.Context(), auth.Verifier{1})
	for _, id := range []string{"global", "retired", "stopped", "missing"} {
		if err := open(ctx, id); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Errorf("open %s returned %v", id, err)
		}
	}
	listen := func(agent string) error {
		_, err := s.ListenBrowser(ctx, connect.NewRequest(&webv1.ListenBrowserRequest{AgentId: agent}))
		return err
	}
	if err := listen("chat"); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("non-lead subscribed: %v", err)
	}
	for _, id := range []string{"lead", "team"} {
		if err := listen(id); err != nil || !s.lease.listening || s.lease.granted {
			t.Fatalf("listen %s: %v", id, err)
		}
		if err := listen(id); connect.CodeOf(err) != connect.CodeAlreadyExists {
			t.Fatalf("replaced an active listener: %v", err)
		}
		if _, err := s.CloseBrowser(ctx, connect.NewRequest(&webv1.CloseBrowserRequest{Token: s.lease.token})); err != nil {
			t.Fatal(err)
		}
	}
	if err := open(ctx, "chat"); err != nil || s.lease.start != "current" {
		t.Fatalf("open active chat returned %v", err)
	}
}

func TestBrowserServiceRoutes(t *testing.T) {
	t.Parallel()
	origins, err := auth.NewOriginPolicy("http://localhost", nil)
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(Options{Origins: origins, Browser: NewBrowserService(nil, leadsOnly), Session: NewSessionService(auth.Password{}, nil)})
	post := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://localhost"+path, strings.NewReader("{}"))
		req.Header.Set("Connect-Protocol-Version", "1")
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response
	}
	server := post(rpc.SessionServiceGetServerProcedure)
	if server.Code != http.StatusOK || !strings.Contains(server.Body.String(), rpc.BrowserServiceName) {
		t.Fatalf("discovery returned %d %s", server.Code, server.Body)
	}
	for _, path := range []string{rpc.BrowserServiceOpenBrowserProcedure, rpc.BrowserServiceListenBrowserProcedure, rpc.BrowserServicePollBrowserProcedure,
		rpc.BrowserServiceAnswerBrowserProcedure, rpc.BrowserServiceCloseBrowserProcedure} {
		res := post(path)
		if res.Code != http.StatusUnauthorized || res.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s without a session returned %d %s", path, res.Code, res.Body)
		}
	}
}

func TestBrowserExchange(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewBrowserService(nil, leadsOnly)
		session := auth.Verifier{1}
		ctx := withVerifier(t.Context(), session)
		request := browserRequest("chat", "start", "read")
		if s.CallTool(ctx, request).GetRefusal() == nil {
			t.Fatal("accepted a call without sharing")
		}
		token := s.open(session, "chat", "start")
		poll := connect.NewRequest(&webv1.PollBrowserRequest{Token: token})
		if _, err := s.PollBrowser(withVerifier(ctx, auth.Verifier{2}), poll); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatalf("another session could poll with the token: %v", err)
		}
		for _, invalid := range []*linkv1.CallToolRequest{
			browserRequest("other", "start", "read"), browserRequest("chat", "old", "read"),
		} {
			if s.CallTool(ctx, invalid).GetRefusal() == nil {
				t.Fatal("another agent or start was allowed")
			}
		}
		done := make(chan *linkv1.CallToolResponse, 1)
		go func() { done <- s.CallTool(ctx, request) }()
		page, err := s.PollBrowser(ctx, poll)
		if err != nil || page.Msg.RequestId != "read" || page.Msg.Command.Action != "read" {
			t.Fatalf("poll: %v %v", page, err)
		}
		if s.CallTool(ctx, browserRequest("chat", "start", "second")).GetRefusal() == nil {
			t.Fatal("queued a second action")
		}
		if next, err := s.PollBrowser(ctx, poll); err != nil || next.Msg.Command != nil {
			t.Fatal("delivered a command twice")
		}
		answer := func(token, id, result string) error {
			_, err := s.AnswerBrowser(ctx, connect.NewRequest(&webv1.AnswerBrowserRequest{Token: token, RequestId: id, Result: result}))
			return err
		}
		if answer("forged", "read", "ok") == nil || answer(token, "other", "ok") == nil || answer(token, "read", strings.Repeat("x", 48<<10+1)) == nil {
			t.Fatal("accepted a forged, stale or oversized reply")
		}
		if err := answer(token, "read", "page"); err != nil {
			t.Fatal(err)
		}
		if r := <-done; r.GetBrowserTab().GetResult() != "page" || strings.Contains(r.String(), token) {
			t.Fatalf("response: %v", r)
		}
		if answer(token, "read", "replay") == nil || s.CallTool(ctx, request).GetRefusal() == nil {
			t.Fatal("accepted a replay")
		}
		go func() { done <- s.CallTool(ctx, browserRequest("chat", "start", "third")) }()
		if _, err := s.PollBrowser(ctx, poll); err != nil {
			t.Fatal(err)
		}
		replacement := s.open(session, "chat", "start")
		if (<-done).GetRefusal() == nil || answer(token, "third", "late") == nil || s.CallTool(ctx, request).GetRefusal() == nil {
			t.Fatal("a revoked command moved to the new lease")
		}
		if _, err := s.CloseBrowser(ctx, connect.NewRequest(&webv1.CloseBrowserRequest{Token: token})); err == nil {
			t.Fatal("an obsolete token closed the new lease")
		}
		if _, err := s.CloseBrowser(ctx, connect.NewRequest(&webv1.CloseBrowserRequest{Token: replacement})); err != nil {
			t.Fatal(err)
		}
		if s.CallTool(ctx, browserRequest("chat", "start", "fourth")).GetRefusal() == nil {
			t.Fatal("accepted a command after close")
		}
	})
}

func TestBrowserTimeoutAndExpiry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewBrowserService(nil, leadsOnly)
		ctx := withVerifier(t.Context(), auth.Verifier{1})
		token := s.open(auth.Verifier{1}, "chat", "start")
		start := time.Now()
		if r := s.CallTool(ctx, browserRequest("chat", "start", "read")); r.GetRefusal() == nil || time.Since(start) != browserActionTime {
			t.Fatal("a missing renderer did not time out")
		}
		poll := connect.NewRequest(&webv1.PollBrowserRequest{Token: token})
		if r, err := s.PollBrowser(ctx, poll); err != nil || r.Msg.Command != nil {
			t.Fatal("delivered an expired action")
		}
		time.Sleep(browserLeaseTime)
		if _, err := s.PollBrowser(ctx, poll); connect.CodeOf(err) != connect.CodePermissionDenied {
			t.Fatal("revived an expired lease")
		}
	})
}

func TestBrowserLeadWaitsForApproval(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		s := NewBrowserService(nil, leadsOnly)
		session := auth.Verifier{3}
		ctx := withVerifier(t.Context(), session)
		token := s.openLocked(session, "lead", "start", true)
		done := make(chan *linkv1.CallToolResponse, 1)
		refused := func(id string) {
			if s.CallTool(ctx, browserRequest("lead", "start", id)).GetRefusal() == nil {
				t.Fatal("read before permission")
			}
		}
		refused("before")
		for _, id := range []string{"denied", "background", "allowed"} {
			req := browserRequest("lead", "start", id)
			c := req.GetBrowserTab()
			c.Action = "open"
			c.Url = "https://example.org/demo"
			if id == "background" {
				off := false
				c.Focus = &off
			}
			go func() { done <- s.CallTool(ctx, req) }()
			poll := connect.NewRequest(&webv1.PollBrowserRequest{Token: token})
			r, err := s.PollBrowser(ctx, poll)
			if err != nil || r.Msg.GetRequestId() != id {
				t.Fatalf("open not delivered: %v", err)
			}
			a := &webv1.AnswerBrowserRequest{Token: token, RequestId: id, Result: "ready"}
			if id == "denied" {
				a.Error = "permission refused"
				a.Result = ""
			}
			if id == "allowed" {
				// The owner takes longer to decide than a normal tool command.
				for range 6 {
					if p, err := s.PollBrowser(ctx, poll); err != nil || p.Msg.Command != nil {
						t.Fatal("permission renewal failed")
					}
				}
			}
			if _, err = s.AnswerBrowser(ctx, connect.NewRequest(a)); err != nil {
				t.Fatal(err)
			}
			if response := <-done; (response.GetRefusal() != nil) != (id == "denied") {
				t.Fatal(response)
			}
			if id != "allowed" {
				refused("after-" + id)
			}
		}
		if !s.lease.granted {
			t.Fatal("foreground grant was lost")
		}
		manual := s.open(session, "lead", "start")
		req := browserRequest("lead", "start", "manual")
		c := req.GetBrowserTab()
		c.Action = "open"
		c.Url = "https://example.org/"
		if s.CallTool(ctx, req).GetRefusal() == nil || s.lease.token != manual {
			t.Fatal("agent silently replaced an owner's share")
		}
	})
}

func (s *BrowserService) open(session auth.Verifier, agent, start string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openLocked(session, agent, start, false)
}

// leadsOnly stands in for the assignment of the Workflow part.
func leadsOnly(_ context.Context, _ *store.ReadTx, agentID string) (bool, error) {
	return agentID == "lead" || agentID == "team", nil
}
