package api

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const maxPageBody = 8 << 20

type pageMachines interface {
	Call(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
}

// BrowserPages is a read-only relay. Its grants are local to this server
// process and cease to work when the owner stops listening to the agent.
type BrowserPages struct {
	browser  *BrowserService
	machines pageMachines
	key      string
	slots    chan struct{}
}

func NewBrowserPages(browser *BrowserService, machines pageMachines) *BrowserPages {
	return &BrowserPages{browser: browser, machines: machines, key: rand.Text(), slots: make(chan struct{}, 8)}
}

func (p *BrowserPages) permission(ctx context.Context, m *webv1.ReadBrowserPageRequest) (*browserLease, string) {
	session, ok := SessionVerifier(ctx)
	if !ok {
		return nil, ""
	}
	p.browser.mu.Lock()
	defer p.browser.mu.Unlock()
	l := p.browser.lease
	if l == nil || l.session != session || l.agent != m.AgentId || !time.Now().Before(l.expires) {
		return nil, ""
	}
	mac := hmac.New(sha256.New, []byte(p.key))
	mac.Write([]byte(l.token + "\x00" + m.Url))
	grant := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if m.Grant == "" {
		if m.Target != "" || l.call == nil || !l.call.delivered || l.call.command.GetAction() != "open" || !matchingPage(l.call.command.GetUrl(), m.Url) {
			return nil, ""
		}
	} else if m.Target == "" || !hmac.Equal([]byte(grant), []byte(m.Grant)) {
		return nil, ""
	}
	return l, grant
}

// The browser adds a slash when the lead gives a bare origin.
func matchingPage(command, page string) bool {
	if command == page {
		return true
	}
	parsed, err := url.Parse(command)
	if err != nil || parsed.Path != "" {
		return false
	}
	parsed.Path = "/"
	return parsed.String() == page
}

// The machine, project and live start are selected by Studio. No machine
// address, authentication header or forwarded cookie comes from the guest.
func (p *BrowserPages) ReadBrowserPage(ctx context.Context, req *connect.Request[webv1.ReadBrowserPageRequest]) (*connect.Response[webv1.ReadBrowserPageResponse], error) {
	invalid := connect.NewError(connect.CodeInvalidArgument, errors.New("Choose a development page on a loopback port."))
	denied := connect.NewError(connect.CodePermissionDenied, errors.New("The browser is no longer open for this agent."))
	unavailable := connect.NewError(connect.CodeUnavailable, errors.New("The agent's runner could not verify a running development server."))
	m := req.Msg
	if len(m.Url) > 8192 {
		return nil, invalid
	}
	address, err := url.Parse(m.Url)
	if err != nil || address.User != nil || (address.Scheme != "http" && address.Scheme != "https") ||
		(address.Hostname() != "127.0.0.1" && address.Hostname() != "localhost") {
		return nil, invalid
	}
	port, err := strconv.ParseUint(address.Port(), 10, 16)
	if err != nil || port < 1024 {
		return nil, invalid
	}
	target := m.Target
	if m.Grant == "" {
		target = address.RequestURI()
	}
	if !validPagePath(target) {
		return nil, invalid
	}
	lease, grant := p.permission(ctx, m)
	if lease == nil {
		return nil, denied
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return nil, unavailable
	case <-lease.closed:
		return nil, denied
	}
	go func() {
		select {
		case <-lease.closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	var machine string
	err = p.browser.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if allowed, err := p.browser.permits(ctx, tx, lease.agent); err != nil || !allowed {
			return err
		}
		return tx.QueryRow(ctx, `SELECT machine_id FROM agents
WHERE id=$1 AND start_id=$2 AND project_id IS NOT NULL
 AND NOT chat_retired AND state IN ('starting','working','idle')`, lease.agent, lease.start).Scan(&machine)
	})
	if err != nil || machine == "" {
		return nil, denied
	}
	exchange := &linkv1.HttpExchange{Method: "GET", Target: target, DevelopmentSite: &linkv1.BrowserDevelopmentSite{
		AgentId: lease.agent, StartId: lease.start, Port: uint32(port), Tls: address.Scheme == "https",
	}}
	result, err := p.machines.Call(ctx, machine, machinecalls.Request{
		Call:   &linkv1.MachineCall{Kind: &linkv1.MachineCall_HttpExchange{HttpExchange: exchange}},
		Upload: []byte{}, Download: maxPageBody,
	})
	head := result.Reply.GetHttpExchange()
	if err != nil || head == nil || result.EndError != nil || len(result.Data) > maxPageBody ||
		head.Status < 200 || head.Status > 599 {
		return nil, unavailable
	}
	if still, _ := p.permission(ctx, m); still != lease || ctx.Err() != nil {
		return nil, denied
	}
	page := &webv1.ReadBrowserPageResponse{Grant: grant, Status: head.Status, Body: result.Data}
	for _, h := range head.Headers {
		if strings.EqualFold(h.Name, "Content-Type") && len(h.Value) < 1024 && !strings.ContainsAny(h.Value, "\x00\r\n") {
			page.ContentType = h.Value
		}
		if strings.EqualFold(h.Name, "Location") && head.Status >= 300 && head.Status < 400 {
			base, _ := address.Parse(target)
			dest, err := base.Parse(h.Value)
			if err != nil || dest.Scheme != address.Scheme || dest.Host != address.Host || dest.User != nil || !validPagePath(dest.RequestURI()) {
				return nil, unavailable
			}
			page.Location = dest.RequestURI()
		}
	}
	return connect.NewResponse(page), nil
}

func validPagePath(target string) bool {
	if len(target) > 8192 || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") ||
		strings.ContainsAny(target, "#\\\r\n\x00") {
		return false
	}
	_, err := url.ParseRequestURI(target)
	return err == nil
}
