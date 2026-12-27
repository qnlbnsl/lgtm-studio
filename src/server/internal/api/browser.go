package api

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/browsercommand"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	browserLeaseTime  = 15 * time.Second
	browserPollTime   = 3 * time.Second
	browserActionTime = 10 * time.Second
)

// BrowserService holds one owner, one agent start and at most one pending command.
// The database is used only to resolve the agent when sharing begins.
type BrowserService struct {
	db *store.Store
	// permits says whether the agent's current assignment has the permission of the browser tab.
	permits BrowserPermit
	mu      sync.Mutex
	lease   *browserLease
	// Keep a bounded history of call identifiers across lease changes.
	// A repeated click must not move to a newly shared tab.
	recent [1024]string
	next   int
}

type browserLease struct {
	session             auth.Verifier
	token, agent, start string
	expires             time.Time
	closed              chan struct{}
	ready               chan struct{}
	polling             bool
	listening, granted  bool
	call                *browserCall
}

type browserCall struct {
	id        string
	command   *webv1.BrowserCommand
	delivered bool
	reply     chan *linkv1.CallToolResponse
}

// BrowserPermit says whether an agent may use the browser tab now.
type BrowserPermit func(ctx context.Context, tx *store.ReadTx, agentID string) (bool, error)

func NewBrowserService(db *store.Store, permits BrowserPermit) *BrowserService {
	return &BrowserService{db: db, permits: permits}
}

func (s *BrowserService) OpenBrowser(ctx context.Context, req *connect.Request[webv1.OpenBrowserRequest]) (*connect.Response[webv1.OpenBrowserResponse], error) {
	token, err := s.begin(ctx, req.Msg.AgentId, false)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.OpenBrowserResponse{Token: token}), nil
}

func (s *BrowserService) ListenBrowser(ctx context.Context, req *connect.Request[webv1.ListenBrowserRequest]) (*connect.Response[webv1.ListenBrowserResponse], error) {
	token, err := s.begin(ctx, req.Msg.AgentId, true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&webv1.ListenBrowserResponse{Token: token}), nil
}

func (s *BrowserService) begin(ctx context.Context, agent string, listen bool) (string, error) {
	session, ok := SessionVerifier(ctx)
	if !ok {
		return "", connect.NewError(connect.CodeUnauthenticated, auth.ErrNoSession)
	}

	if agent == "" || len(agent) > 128 || strings.ContainsRune(agent, 0) {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("Choose an active agent."))
	}
	var start string
	var allowed bool
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := tx.QueryRow(ctx, `
SELECT start_id FROM agents
WHERE id = $1 AND start_id IS NOT NULL AND role <> 'global_chat' AND NOT chat_retired
    AND state IN ('starting', 'working', 'idle')`, agent).Scan(&start); err != nil || !listen {
			return err
		}
		var err error
		allowed, err = s.permits(ctx, tx, agent)
		return err
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", connect.NewError(connect.CodeUnavailable, errors.New("The agent could not be checked."))
	}
	if start == "" {
		return "", connect.NewError(connect.CodeFailedPrecondition, errors.New("Choose an active agent with Studio tools."))
	}
	if listen && !allowed {
		return "", connect.NewError(connect.CodePermissionDenied, errors.New("The agent's profile does not have the browser tab."))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if listen && s.lease != nil && time.Now().Before(s.lease.expires) {
		return "", connect.NewError(connect.CodeAlreadyExists, errors.New("Another chat is using the browser."))
	}
	return s.openLocked(session, agent, start, listen), nil
}

func (s *BrowserService) openLocked(session auth.Verifier, agent, start string, listen bool) string {
	if s.lease != nil {
		close(s.lease.closed)
	}
	s.lease = &browserLease{
		session: session, token: rand.Text(), agent: agent, start: start,
		listening: listen, granted: !listen,
		expires: time.Now().Add(browserLeaseTime), closed: make(chan struct{}), ready: make(chan struct{}, 1),
	}
	return s.lease.token
}

func (s *BrowserService) current(ctx context.Context, token string) bool {
	session, ok := SessionVerifier(ctx)
	l := s.lease
	return ok && l != nil && session == l.session && token == l.token && time.Now().Before(l.expires)
}

func browserClosed() error {
	return connect.NewError(connect.CodePermissionDenied, errors.New("The browser tab is no longer shared."))
}

func (s *BrowserService) CloseBrowser(ctx context.Context, req *connect.Request[webv1.CloseBrowserRequest]) (*connect.Response[webv1.CloseBrowserResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.current(ctx, req.Msg.Token) {
		return nil, browserClosed()
	}
	close(s.lease.closed)
	s.lease = nil
	return connect.NewResponse(&webv1.CloseBrowserResponse{}), nil
}

func (s *BrowserService) PollBrowser(ctx context.Context, req *connect.Request[webv1.PollBrowserRequest]) (*connect.Response[webv1.PollBrowserResponse], error) {
	s.mu.Lock()
	if !s.current(ctx, req.Msg.Token) {
		s.mu.Unlock()
		return nil, browserClosed()
	}
	l := s.lease
	if l.polling {
		s.mu.Unlock()
		return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("A browser poll is already waiting."))
	}
	l.polling = true
	l.expires = time.Now().Add(browserLeaseTime)
	s.mu.Unlock()

	select {
	case <-l.closed:
	case <-l.ready:
	case <-ctx.Done():
	case <-time.After(browserPollTime):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l.polling = false
	if !s.current(ctx, req.Msg.Token) {
		return nil, browserClosed()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	res := &webv1.PollBrowserResponse{}
	if c := l.call; c != nil && !c.delivered {
		c.delivered = true
		res.RequestId, res.Command = c.id, c.command
	}
	return connect.NewResponse(res), nil
}

func (s *BrowserService) AnswerBrowser(ctx context.Context, req *connect.Request[webv1.AnswerBrowserRequest]) (*connect.Response[webv1.AnswerBrowserResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := req.Msg
	if !s.current(ctx, m.Token) {
		return nil, browserClosed()
	}
	c := s.lease.call
	if c == nil || !c.delivered || c.id != m.RequestId {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("This browser action is no longer waiting."))
	}
	if len(m.Result) > 48<<10 || len(m.Error) > 2<<10 || m.Error != "" && m.Result != "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The browser reply is invalid or too large."))
	}
	s.lease.call = nil
	// A lead listener is not a grant. Its desktop must acknowledge an
	// approved, visible tab before any content command can be relayed.
	if c.command.Action == "open" {
		s.lease.granted = m.Error == "" && m.Result != "" && (c.command.Focus == nil || c.command.GetFocus())
	}
	if m.Error != "" {
		c.reply <- browserRefusal(m.Error)
	} else {
		c.reply <- &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_BrowserTab{
			BrowserTab: &linkv1.BrowserTabResult{Result: m.Result},
		}}
	}
	return connect.NewResponse(&webv1.AnswerBrowserResponse{}), nil
}

func browserRefusal(sentence string) *linkv1.CallToolResponse {
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
		Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, Sentence: sentence,
	}}}
}

// CallTool runs only after Link has verified the current machine, run and working start.
func (s *BrowserService) CallTool(ctx context.Context, req *linkv1.CallToolRequest) *linkv1.CallToolResponse {
	command := req.GetBrowserTab()
	if ctx.Err() != nil {
		return browserRefusal("The browser action was cancelled.")
	}
	if !browsercommand.Valid(command) {
		return browserRefusal("Use open, read, click, fill, scroll or navigate with the arguments for that action.")
	}
	s.mu.Lock()
	l := s.lease
	if l == nil || req.AgentId != l.agent || req.StartId != l.start || !time.Now().Before(l.expires) {
		s.mu.Unlock()
		return browserRefusal("The owner is not sharing a browser tab with this session.")
	}
	if command.Action == "open" && !l.listening {
		s.mu.Unlock()
		return browserRefusal("Stop the current manual tab share before asking a lead to open a new tab.")
	}
	if command.Action != "open" && !l.granted {
		s.mu.Unlock()
		return browserRefusal("Open a tab with focus or ask the owner to share one before reading it.")
	}
	if l.call != nil || slices.Contains(s.recent[:], req.CallId) {
		s.mu.Unlock()
		return browserRefusal("This browser action is a duplicate or another action is still waiting.")
	}
	s.recent[s.next] = req.CallId
	s.next = (s.next + 1) % len(s.recent)
	if command.Action == "open" {
		l.granted = false
	}
	c := &browserCall{id: req.CallId, command: command, reply: make(chan *linkv1.CallToolResponse, 1)}
	l.call = c
	select {
	case l.ready <- struct{}{}:
	default:
	}
	s.mu.Unlock()
	timeout := browserActionTime
	switch command.Action {
	case "open", "click", "fill", "navigate":
		timeout = 75 * time.Second
	}
	select {
	case reply := <-c.reply:
		return reply
	case <-ctx.Done():
	case <-l.closed:
	case <-time.After(timeout):
	}
	s.mu.Lock()
	if l.call == c {
		l.call = nil
	}
	s.mu.Unlock()
	return browserRefusal("The browser action ended without confirmation. Check the tab before trying again.")
}
