package api_test

import (
	"net/http"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
)

// TestEveryArchitectureProcedureIsRouted takes every method of ArchitectureService from the
// contract. The router dispatches each one, so a call without a session is refused for the missing
// sign-in and not as an unknown procedure, and a browser's preflight from the website's origin is
// allowed. A procedure that the contract gained and the router forgot, as the consent for the map
// tools was (issue 2407), fails here.
func TestEveryArchitectureProcedureIsRouted(t *testing.T) {
	t.Parallel()
	options := agentRouterOptions(t, sessionDatabase{})
	options.Architecture = lgtmv1connect.UnimplementedArchitectureServiceHandler{}
	handler := api.NewHandler(options)
	methods := lgtmv1.File_lgtm_v1_architecture_proto.Services().ByName("ArchitectureService").Methods()
	if methods.Len() == 0 {
		t.Fatal("The contract has no Architecture methods.")
	}
	for i := range methods.Len() {
		procedure := "/" + lgtmv1connect.ArchitectureServiceName + "/" + string(methods.Get(i).Name())
		t.Run(string(methods.Get(i).Name()), func(t *testing.T) {
			t.Parallel()
			if !methods.Get(i).IsStreamingServer() {
				res := serveRequest(handler, jsonProcedure(t, procedure, "{}"))
				requireConnectJSONError(t, res, http.StatusUnauthorized, connect.CodeUnauthenticated, "Sign in to continue.")
			}
			req := jsonProcedure(t, procedure, "{}")
			req.Method = http.MethodOptions
			req.Header.Set("Origin", projectAllowedOrigin)
			req.Header.Set("Access-Control-Request-Method", http.MethodPost)
			req.Header.Set("Access-Control-Request-Headers", "content-type, lgtm-request-key")
			if res := serveRequest(handler, req); res.Code != http.StatusNoContent {
				t.Errorf("The browser's preflight of %s returned HTTP %d, want 204.", procedure, res.Code)
			}
		})
	}
}
