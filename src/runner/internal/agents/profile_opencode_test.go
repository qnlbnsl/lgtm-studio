package agents

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/localmodel"
)

func TestOpenCodeBoundarySurvivesRestart(t *testing.T) {
	r := &Runner{dir: t.TempDir()}
	req := policyStart()
	req.AgentId = "private"
	req.LaunchPolicy.LocalOnly = true
	if err := r.rememberLocal(req); err != nil {
		t.Fatal(err)
	}
	r = &Runner{dir: r.dir}
	req.LaunchPolicy.LocalOnly = false
	if r.rememberLocal(req) == nil {
		t.Fatal("hosted command after local start")
	}
	req.AgentId = "unrelated"
	if err := r.rememberLocal(req); err != nil {
		t.Fatal(err)
	}
}

func TestOpenCodeRequiresLocalPolicy(t *testing.T) {
	if validateModelPolicy(&linkv1.StartAgent{Harness: openCodeHarness}) == nil || validateGenerationPolicy(&linkv1.GenerateText{Harness: openCodeHarness}) == nil {
		t.Fatal("accepted an assignment without approval")
	}
	request := policyStart()
	request.LaunchPolicy.LocalOnly = true
	if validateModelPolicy(request) == nil {
		t.Fatal("accepted a hosted start on a local-only assignment")
	}
	request.Harness = openCodeHarness
	request.LaunchPolicy.Placement.SignInId = "local:machine:opencode"
	request.LaunchPolicy.ApprovedModel.Model.Harness = openCodeHarness
	request.LaunchPolicy.ApprovedModel.Model.Vendor = "hosted"
	if validateModelPolicy(request) == nil {
		t.Fatal("accepted a hosted vendor")
	}
}

func TestOpenCodeEndpoint(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	for _, raw := range []string{"https://example.org/v1", "http://bad..name:8080", "file:///models", server.URL + "/../admin", server.URL + "/v1?key=x", strings.Replace(server.URL, "//", "//user@", 1)} {
		if localmodel.ValidURL(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
	if !localmodel.ValidURL("http://model.home:8080/v1") || !localmodel.ValidURL(server.URL+"/api/v1/") {
		t.Fatal("refused a loopback endpoint")
	}
}

func TestOpenCodePrivateNamesAndAddresses(t *testing.T) {
	listen, err := net.Listen("tcp4", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listen.Close()
	_, port, _ := net.SplitHostPort(listen.Addr().String())
	conn, err := dialPrivate(t.Context(), "tcp4", net.JoinHostPort("localhost", port))
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	shared := netip.AddrFrom4([4]byte{100, 64, 1, 1})
	public := netip.AddrFrom4([4]byte{192, 0, 2, 1})
	if !localmodel.Private(shared) || localmodel.Private(public) {
		t.Fatal("wrong address boundary")
	}
	if _, err = dialPrivate(t.Context(), "tcp", net.JoinHostPort(public.String(), port)); err != localUnavailable {
		t.Fatal("public numeric address admitted")
	}
}

func TestOpenCodeModelBoundary(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			t.Error("missing dedicated credential")
		}
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, `{"data":[{"id":"local:4b"},{"id":"local:4b"},{"id":"invalid#id"},{"id":"/folder/model@v 2","max_model_len":16384}]}`)
		case "/chat/completions":
			calls.Add(1)
			http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
		default:
			t.Error("followed a redirect")
		}
	}))
	defer upstream.Close()
	state := t.TempDir()
	if writePrivateFile(state, openCodeAddress, []byte(upstream.URL)) != nil {
		t.Fatal("creating local profile failed")
	}
	p, err := localModels(t.Context(), state, localCredential{upstream.URL, "test"})
	if err != nil || len(p.models) != 2 || p.models[0] != "local:4b" || p.windows["/folder/model@v 2"] != 16384 {
		t.Fatal("wrong model inventory")
	}
	for _, selection := range []string{"other/local:4b", p.prefix + "missing", ""} {
		if _, closeRelay, err := prepareOpenCode(t.Context(), state, state, selection, new(uint32), localCredential{upstream.URL, "test"}, nil); err != localUnavailable {
			if closeRelay != nil {
				closeRelay()
			}
			t.Fatal("permitted a missing model or a different endpoint")
		}
	}
	handler := p.completions(p.models[0])
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/v1/chat/completions", `{"model":"different"}`, 403},
		{"/v1/chat/completions", `{"model":"different","Model":"local:4b"}`, 403},
		{"/v1/completions", `{"model":"local:4b"}`, 403},
		{"/v1/chat/completions?target=other", `{"model":"local:4b"}`, 403},
		{"/v1/chat/completions", `{"model":"local:4b"}`, 400},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.status || w.Header().Get("Location") != "" {
			t.Errorf("unexpected relay response %d", w.Code)
		}
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected model calls")
	}
	if writePrivateFile(state, openCodeAddress, []byte(upstream.URL+"/changed")) != nil {
		t.Fatal("changing endpoint failed")
	}
	if _, err := localModels(t.Context(), state, localCredential{upstream.URL, "test"}); err != localUnavailable {
		t.Fatal("reused credential on another endpoint")
	}
}
