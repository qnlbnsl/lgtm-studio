package api_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"connectrpc.com/connect"

	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
)

// GetServer lists the Connection service once it is mounted, and each of its calls needs a session.
func TestConnectionServiceRoutes(t *testing.T) {
	t.Parallel()
	for _, mounted := range []bool{false, true} {
		options := agentRouterOptions(t, sessionDatabase{})
		if mounted {
			options.Connections = webrpc.UnimplementedConnectionServiceHandler{}
		}
		handler := api.NewHandler(options)
		res := serveRequest(handler, jsonProcedure(t, webrpc.SessionServiceGetServerProcedure, "{}"))
		var reply struct{ Services []string }
		if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &reply) != nil {
			t.Fatalf("GetServer returned HTTP %d or an invalid reply.", res.Code)
		}
		if slices.Contains(reply.Services, webrpc.ConnectionServiceName) != mounted {
			t.Errorf("With the service mounted %t, GetServer listed %v.", mounted, reply.Services)
		}
	}

	options := agentRouterOptions(t, sessionDatabase{})
	options.Connections = webrpc.UnimplementedConnectionServiceHandler{}
	handler := api.NewHandler(options)
	for _, procedure := range []string{
		webrpc.ConnectionServiceListGitHubAccountsProcedure,
		webrpc.ConnectionServiceConnectGitHubProcedure,
		webrpc.ConnectionServiceDisconnectGitHubProcedure,
		webrpc.ConnectionServiceSearchGitHubRepositoriesProcedure,
		webrpc.ConnectionServiceListGitHubPullsProcedure,
		webrpc.ConnectionServicePrepareGitHubReviewProcedure,
		webrpc.ConnectionServiceSubmitGitHubReviewProcedure,
	} {
		res := serveRequest(handler, jsonProcedure(t, procedure, "{}"))
		requireConnectJSONError(t, res, http.StatusUnauthorized, connect.CodeUnauthenticated, "Sign in to continue.")

		req := jsonProcedure(t, procedure, "{}")
		req.Method = http.MethodOptions
		req.Header.Set("Origin", projectAllowedOrigin)
		req.Header.Set("Access-Control-Request-Method", http.MethodPost)
		req.Header.Set("Access-Control-Request-Headers", "content-type, lgtm-request-key")
		if res := serveRequest(handler, req); res.Code != http.StatusNoContent {
			t.Errorf("The preflight of %s returned HTTP %d, want 204.", procedure, res.Code)
		}
	}
}
