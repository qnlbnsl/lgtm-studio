package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type pageClient struct {
	t        *testing.T
	calls    int
	path     string
	redirect string
}

func (client *pageClient) Call(ctx context.Context, machine string, request machinecalls.Request) (machinecalls.Result, error) {
	client.calls++
	exchange := request.Call.GetHttpExchange()
	site := exchange.GetDevelopmentSite()
	if machine != "build" || site.GetStartId() != "this-start" || site.GetAgentId() != "lead" || site.GetPort() != 4179 || !site.GetTls() ||
		exchange.Method != "GET" || exchange.Target != client.path || len(exchange.Headers) != 0 || request.Upload == nil || len(request.Upload) != 0 || request.Download != maxPageBody {
		client.t.Fatalf("wrong forwarding request %v", request)
	}
	head := &linkv1.HttpResponseHead{Status: 200, Headers: []*linkv1.HttpHeader{
		{Name: "Content-Type", Value: "text/html"}, {Name: "Set-Cookie", Value: "bad=1"},
	}}
	if client.redirect != "" {
		head.Status = 302
		head.Headers = append(head.Headers, &linkv1.HttpHeader{Name: "Location", Value: client.redirect})
	}
	return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_HttpExchange{HttpExchange: head}}, Data: []byte("page")}, nil
}

func TestBrowserForwardLease(t *testing.T) {
	t.Parallel()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "pages.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE agents(id text,machine_id text,start_id text,project_id text,role text,state text,chat_retired boolean);
 INSERT INTO agents VALUES ('lead','build','this-start','project','lead','working',false)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	browser := NewBrowserService(db, leadsOnly)
	client := &pageClient{t: t, path: "/app?q=a"}
	pages := NewBrowserPages(browser, client)
	origins, _ := auth.NewOriginPolicy("http://localhost", nil)
	handler := NewHandler(Options{Origins: origins, Browser: browser, BrowserPages: pages, Session: NewSessionService(auth.Password{}, nil)})
	req := httptest.NewRequest(http.MethodPost, "http://localhost"+rpc.BrowserForwardServiceReadBrowserPageProcedure, strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusUnauthorized || rr.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unauthenticated request returned %d", rr.Code)
	}

	session := auth.Verifier{3}
	browser.open(session, "lead", "this-start")
	ctx := withVerifier(t.Context(), session)
	const address = "https://127.0.0.1:4179/app?q=a#fragment"
	m := &webv1.ReadBrowserPageRequest{AgentId: "lead", Url: address}
	refuse := func(ctx context.Context) {
		t.Helper()
		calls := client.calls
		if _, err := pages.ReadBrowserPage(ctx, connect.NewRequest(m)); err == nil || calls != client.calls {
			t.Fatalf("allowed request %v: %v", m, err)
		}
	}
	read := func() *webv1.ReadBrowserPageResponse {
		t.Helper()
		result, err := pages.ReadBrowserPage(ctx, connect.NewRequest(m))
		if err != nil {
			t.Fatal(err)
		}
		return result.Msg
	}
	refuse(ctx)
	browser.lease.call = &browserCall{command: &webv1.BrowserCommand{Action: "open", Url: address}, delivered: true}
	refuse(withVerifier(t.Context(), auth.Verifier{4}))
	m.Url = "http://other"
	refuse(ctx)
	m.Url = "http://localhost:8080"
	refuse(ctx)
	m.Url = address
	first := read()
	if first.Status != 200 || first.ContentType != "text/html" || string(first.Body) != "page" || first.Grant == "" {
		t.Fatalf("bad response %v", first)
	}
	browser.lease.call = nil
	refuse(ctx)
	m.Grant = first.Grant
	for _, bad := range []string{"", "https://other", "//other", "/\\other", "/\n", "/a#b"} {
		m.Target = bad
		refuse(ctx)
	}
	m.Target = "/app/assets.js"
	client.path = m.Target
	m.Url = "https://127.0.0.1:4180/"
	refuse(ctx)
	m.Url = address
	read()
	client.redirect = "next"
	if got := read().Location; got != "/app/next" {
		t.Fatal(got)
	}
	client.redirect = "http://localhost:8080/"
	if _, err := pages.ReadBrowserPage(ctx, connect.NewRequest(m)); err == nil {
		t.Fatal("cross-origin redirect accepted")
	}
	browser.lease.expires = time.Now().Add(-time.Second)
	refuse(ctx)
	browser.open(session, "lead", "this-start")
	refuse(ctx)
}

func TestBrowserForwardBareOrigin(t *testing.T) {
	t.Parallel()
	if !matchingPage("http://localhost:4179", "http://localhost:4179/") || matchingPage("http://localhost:4179", "http://localhost:4179/other") {
		t.Fatal("the native browser canonicalizes the root slash only")
	}
}
