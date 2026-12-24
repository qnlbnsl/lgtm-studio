package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

// A method that the router does not know answers as one that is not built, so a new one is easy to forget.
func TestEveryRunnerMethodIsServed(t *testing.T) {
	t.Parallel()
	fixture := newSessionDatabase(t)
	handler := api.NewHandler(api.Options{
		Origins: testOriginPolicy(t, loopbackOrigin), Sessions: fixture.sessions,
		Clients: lgtmv1connect.UnimplementedRunnerServiceHandler{},
	})
	token := issueTestSession(t, fixture.sessions)
	methods := webv1.File_lgtm_v1_runners_proto.Services().ByName("RunnerService").Methods()
	for i := range methods.Len() {
		name := string(methods.Get(i).Name())
		req := httptest.NewRequest(http.MethodPost, "/lgtm.v1.RunnerService/"+name, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		req.Header.Set("Origin", loopbackOrigin)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})
		// The unfinished service names the method. A stream refuses the content type of a single call.
		res := serveRequest(handler, req)
		if res.Code != http.StatusUnsupportedMediaType && !strings.Contains(res.Body.String(), "RunnerService."+name+" ") {
			t.Errorf("%s is not served: %d %s", name, res.Code, res.Body.String())
		}
	}
}
