package api_test

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
)

// Every route must go through the session gate, including read-only requests.
// Invalid bodies should reach the actual service only for signed-in callers.
func TestChatRoutes(t *testing.T) {
	t.Parallel()
	fixture := newSessionDatabase(t)
	token := issueTestSession(t, fixture.sessions)
	options := api.Options{
		Origins:  testOriginPolicy(t, loopbackOrigin, projectAllowedOrigin),
		Sessions: fixture.sessions,
		Session:  api.NewSessionService(fixture.password, fixture.sessions),
	}
	for _, mounted := range []bool{false, true} {
		if mounted {
			options.Chats = chats.New(nil, nil, nil)
		}
		server := startHTTP2(t, api.NewHandler(options))
		session := rpc.NewSessionServiceClient(server.Client(), server.URL)
		res, err := session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(res.Msg.Services, rpc.ChatServiceName) != mounted {
			t.Fatalf("Discovery with chats mounted=%t returned %v", mounted, res.Msg.Services)
		}
		for _, procedure := range []string{
			rpc.ChatServiceListChatsProcedure, rpc.ChatServiceCreateChatProcedure,
			rpc.ChatServiceRenameChatProcedure, rpc.ChatServiceGetReadUpProcedure,
			rpc.ChatServiceSetReadUpProcedure, rpc.ChatServiceProposePromotionProcedure,
			rpc.ChatServiceAnswerPromotionProcedure,
		} {
			route := projectRoute{name: procedure, procedure: procedure}
			anonymous := sendProjectRequest(t, server, route, []byte("{}"), "json", false, projectAllowedOrigin, "")
			anonymous.requireError(t, route, connect.CodeUnauthenticated, sessionRequired)
			signedIn := sendProjectRequest(t, server, route, []byte("{}"), "json", false, projectAllowedOrigin, token)
			if mounted {
				signedIn.requireError(t, route, connect.CodeInvalidArgument, "The chat scope, identifier or text is invalid.")
			} else {
				signedIn.requireError(t, route, connect.CodeUnimplemented, "This call is not implemented.")
			}
		}
	}
}
