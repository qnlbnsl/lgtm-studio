package agents

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestBrowserDevelopmentRead(t *testing.T) {
	t.Parallel()
	var generator Generator
	l := newLead("agent", "start", "run")
	l.held = true
	r := &Runner{dir: t.TempDir(), leads: map[string]*lead{l.id: l}}
	generator.Keep(r)
	root := os.Getpid()
	self, err := nativeGuardProcess(root)
	if err != nil {
		t.Fatal(err)
	}
	boot, err := nativeGuardBoot()
	if err != nil {
		t.Fatal(err)
	}
	record := guardJournal{AgentID: l.agent, StartID: l.id, GuardPID: root, GuardStartTime: self.start, BootIdentity: boot, CheckoutPath: t.TempDir()}
	save := func() {
		if err := writeGuardJournal(r.journalPath(l.id), record); err != nil {
			t.Fatal(err)
		}
	}
	save()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/screen?theme=dark" || r.Method != "GET" || r.Header.Get("Cookie") != "" {
			t.Error("wrong request")
		}
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Set-Cookie", "hide=me")
		io.WriteString(w, "owned page")
	})
	for _, tls := range []bool{false, true} {
		server := httptest.NewUnstartedServer(handler)
		if tls {
			server.StartTLS()
		} else {
			server.Start()
		}
		defer server.Close()
		site := &linkv1.BrowserDevelopmentSite{AgentId: l.agent, StartId: l.id, Port: uint32(server.Listener.Addr().(*net.TCPAddr).Port), Tls: tls}
		req := &linkv1.HttpExchange{DevelopmentSite: site, Method: "GET", Target: "/screen?theme=dark"}
		head, body, refused := generator.Exchange(t.Context(), req, nil)
		if refused != nil {
			t.Fatalf("agent's own server unavailable, tls=%v: %v", tls, refused)
		}
		data, err := io.ReadAll(body)
		body.Close()
		if err != nil || string(data) != "owned page" || head.Status != 200 || len(head.Headers) != 1 || head.Headers[0].Name != "Content-Type" {
			t.Fatalf("unexpected answer %v, %q", head, data)
		}
		reject := func() {
			t.Helper()
			if _, body, refusal := generator.Exchange(t.Context(), req, nil); refusal == nil {
				body.Close()
				t.Fatal("invalid site allowed")
			}
		}
		record.GuardStartTime++
		save()
		reject()
		record.GuardStartTime--
		save()
		site.StartId = "other"
		reject()
		site.StartId = l.id
		site.AgentId = "other"
		reject()
		site.AgentId = l.agent
		req.Method = "POST"
		reject()
		req.Method = "GET"
		req.Target = "//remote"
		reject()
		req.Target = "/"
		req.Headers = []*linkv1.HttpHeader{{Name: "Authorization", Value: "no"}}
		reject()
		site.Port = 80
		reject()
	}
}

// A loopback service outside of the keeper's process tree must never receive
// even a request line. Use a live child as a keeper with no listeners.
func TestBrowserRefusesUnrelatedListener(t *testing.T) {
	t.Parallel()
	if os.Getenv("LGTM_BROWSER_TEST_CHILD") == "1" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestBrowserRefusesUnrelatedListener$")
	child.Env = append(os.Environ(), "LGTM_BROWSER_TEST_CHILD=1")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { input.Close(); child.Wait() }()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	parent, err := nativeGuardProcess(child.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dialAgentSite(t.Context(), child.Process.Pid, parent.start, listener.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatal("dialed a listener outside of this agent's process tree")
	}
}
