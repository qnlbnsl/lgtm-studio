package linktest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// The relay and the tap of sprint 5 forward the two calls of a start's agent files beside the
// stream to the server, with the runner's connection token (stage 2, part 10, rules 15e and 23).
// Every start of Claude Code or Codex carries StartAgent.files_sha256, because its settings file is
// composed even when no level holds a document (rule 19). Without these forwards the embedded
// handler answers `unimplemented`, and every start of the paired checks fails as "instructions
// missing". Neither forward keeps a copy of its call, because GetStartSecrets carries secrets.

func (r *relay) GetStartFiles(ctx context.Context, call *connect.Request[linkv1.GetStartFilesRequest]) (*connect.Response[linkv1.GetStartFilesResponse], error) {
	return forwardStartFiles(ctx, r.upstream, call)
}

func (r *relay) GetStartSecrets(ctx context.Context, call *connect.Request[linkv1.GetStartSecretsRequest]) (*connect.Response[linkv1.GetStartSecretsResponse], error) {
	return forwardStartSecrets(ctx, r.upstream, call)
}

func (p *sprintFiveOutputTap) GetStartFiles(ctx context.Context, call *connect.Request[linkv1.GetStartFilesRequest]) (*connect.Response[linkv1.GetStartFilesResponse], error) {
	return forwardStartFiles(ctx, p.upstream, call)
}

func (p *sprintFiveOutputTap) GetStartSecrets(ctx context.Context, call *connect.Request[linkv1.GetStartSecretsRequest]) (*connect.Response[linkv1.GetStartSecretsResponse], error) {
	return forwardStartSecrets(ctx, p.upstream, call)
}

func forwardStartFiles(ctx context.Context, upstream linkv1connect.LinkServiceClient, call *connect.Request[linkv1.GetStartFilesRequest]) (*connect.Response[linkv1.GetStartFilesResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := upstream.GetStartFiles(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

func forwardStartSecrets(ctx context.Context, upstream linkv1connect.LinkServiceClient, call *connect.Request[linkv1.GetStartSecretsRequest]) (*connect.Response[linkv1.GetStartSecretsResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := upstream.GetStartSecrets(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

// agentFilesSidePeer stands for the server behind the relay or the tap. It answers both calls of
// agent files and keeps the token that it received.
type agentFilesSidePeer struct {
	linkv1connect.UnimplementedLinkServiceHandler
	mu     sync.Mutex
	tokens []string
}

func (p *agentFilesSidePeer) keep(token string) {
	p.mu.Lock()
	p.tokens = append(p.tokens, token)
	p.mu.Unlock()
}

func (p *agentFilesSidePeer) GetStartFiles(_ context.Context, call *connect.Request[linkv1.GetStartFilesRequest]) (*connect.Response[linkv1.GetStartFilesResponse], error) {
	p.keep(call.Header().Get(sprintSevenTokenHeader))
	return connect.NewResponse(&linkv1.GetStartFilesResponse{Pages: 1, Files: []*linkv1.AgentFile{
		{Path: "settings.json", Content: []byte("{}")},
	}}), nil
}

func (p *agentFilesSidePeer) GetStartSecrets(_ context.Context, call *connect.Request[linkv1.GetStartSecretsRequest]) (*connect.Response[linkv1.GetStartSecretsResponse], error) {
	p.keep(call.Header().Get(sprintSevenTokenHeader))
	return connect.NewResponse(&linkv1.GetStartSecretsResponse{}), nil
}

// TestAgentFilesPassTheRelayAndTheTap proves that the relay of the paired checks and the tap of
// sprint 5 forward GetStartFiles and GetStartSecrets with the runner's token and return the
// server's answer. It needs no database.
func TestAgentFilesPassTheRelayAndTheTap(t *testing.T) {
	t.Parallel()
	peer := new(agentFilesSidePeer)
	_, handler := linkv1connect.NewLinkServiceHandler(peer)
	upstream := httptest.NewUnstartedServer(handler)
	upstream.Config.Protocols = new(http.Protocols)
	upstream.Config.Protocols.SetUnencryptedHTTP2(true)
	upstream.Start()
	t.Cleanup(upstream.Close)
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: &http.Transport{Protocols: protocols}}
	server := linkv1connect.NewLinkServiceClient(client, upstream.URL)
	r := startRelay(t, server)
	tap := startSprintFiveOutputTap(t, server)

	for name, link := range map[string]linkv1connect.LinkServiceClient{
		"relay": linkv1connect.NewLinkServiceClient(client, r.address),
		"tap":   tap.client,
	} {
		files := connect.NewRequest(&linkv1.GetStartFilesRequest{AgentId: "agent", StartId: "start"})
		files.Header().Set(sprintSevenTokenHeader, name+"-files")
		reply, err := link.GetStartFiles(t.Context(), files)
		if err != nil || reply.Msg.GetPages() != 1 || len(reply.Msg.GetFiles()) != 1 {
			t.Fatalf("The %s did not return the server's agent files (%s).", name, sprintSevenErr(err))
		}
		secrets := connect.NewRequest(&linkv1.GetStartSecretsRequest{AgentId: "agent", StartId: "start"})
		secrets.Header().Set(sprintSevenTokenHeader, name+"-secrets")
		if _, err := link.GetStartSecrets(t.Context(), secrets); err != nil {
			t.Fatalf("The %s did not return the server's secrets (%s).", name, sprintSevenErr(err))
		}
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	tokens := slices.Sorted(slices.Values(peer.tokens))
	if want := []string{"relay-files", "relay-secrets", "tap-files", "tap-secrets"}; !slices.Equal(tokens, want) {
		t.Fatalf("The server received the tokens %v, want %v.", tokens, want)
	}
}
