package linktest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"golang.org/x/net/websocket"
)

// The only address the desktop can reach strips the deployment prefix and rewrites
// both Host and Origin. The server and the registered site run on the real runner link.
func TestPreviewOverOneAddress(t *testing.T) {
	t.Parallel()
	product := http.NewServeMux()
	product.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// The runner checks readiness with a credential-free HEAD before the viewer arrives.
		if r.Method == http.MethodHead {
			return
		}
		if r.Header.Get("Cookie") != "theme=dark" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Lgtm-Frame") != "" {
			t.Error("the product received the wrong credentials")
		}
		w.Header().Set("Content-Security-Policy", "script-src 'self'")
		io.WriteString(w, `<script src="/assets/x.js"></script>`)
	})
	product.HandleFunc("/assets/x.js", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "reload()")
	})
	product.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/assets/x.js", http.StatusFound)
	})
	product.HandleFunc("/absolute", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://"+r.Host+"/assets/x.js", http.StatusTemporaryRedirect)
	})
	product.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		io.Copy(w, r.Body)
	})
	finish := make(chan struct{})
	product.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "first")
		w.(http.Flusher).Flush()
		select {
		case <-finish:
			io.WriteString(w, "last")
		case <-r.Context().Done():
		}
	})
	product.Handle("/ws", websocket.Handler(func(ws *websocket.Conn) { io.Copy(ws, ws) }))
	f, id, _ := sharedSite(t, product)
	frame := f.open(t, id)
	if !strings.HasPrefix(frame.GetRelayPath(), "/frames/") {
		t.Fatal("no relay address")
	}

	server, _ := url.Parse(f.server.URL)
	proxy := httputil.NewSingleHostReverseProxy(server)
	proxy.FlushInterval = -1
	proxy.ModifyResponse = func(res *http.Response) error {
		if res.StatusCode != 101 && res.Header.Get("Content-Security-Policy") != "sandbox allow-scripts allow-popups allow-forms" {
			t.Error("missing sandbox on the website origin")
		}
		return nil
	}
	front := httptest.NewTLSServer(http.StripPrefix("/lgtm", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, frame.GetRelayPath()) || r.Header.Get("Authorization") != "" || strings.Contains(r.Header.Get("Cookie"), "lgtm_") {
			t.Error("the desktop sent a request outside the frame or passed Studio credentials")
		}
		r.Host = server.Host
		r.Header.Set("Origin", server.String())
		proxy.ServeHTTP(w, r)
	})))
	defer front.Close()
	pin := sha256.Sum256(front.Certificate().Raw)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "--input-type=module", "-e", `
		import { openLoopback, fingerprint } from '../../../client/electron/loopback.mjs';
		const [, url, pin, path] = process.argv;
		const bridge = openLoopback(new URL(url), { trust: cert => fingerprint(cert) === pin });
		console.log((await bridge.openFrame(path)).url);
	`, front.URL+"/lgtm/", "sha256/"+base64.StdEncoding.EncodeToString(pin[:]), frame.GetRelayPath())
	cmd.Stderr = os.Stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); cmd.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	local, err := url.Parse(strings.TrimSpace(line))
	if err != nil || !strings.HasSuffix(local.Hostname(), ".localhost") {
		t.Fatal("missing desktop origin")
	}
	// Chromium resolves *.localhost itself. Dial that same listener with the exact browser Host.
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", local.Port()))
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Host != local.Host || len(via) > 2 {
			return http.ErrUseLastResponse
		}
		return nil
	}, Transport: &http.Transport{DialContext: dial}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	call := func(method, path, body string, status int) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, local.String()+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Cookie", "lgtm_session=private; theme=dark")
		req.Header.Set("Authorization", "Bearer private")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status {
			res.Body.Close()
			t.Fatalf("%s returned %d", path, res.StatusCode)
		}
		return res
	}
	for _, tc := range []struct{ method, path, body, want string }{
		{"GET", "", "", `<script src="/assets/x.js"></script>`},
		{"GET", "assets/x.js", "", "reload()"},
		{"GET", "redirect", "", "reload()"},
		{"GET", "absolute", "", "reload()"},
		{"POST", "upload", "file contents", "file contents"},
	} {
		res := call(tc.method, tc.path, tc.body, 200)
		body, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || string(body) != tc.want {
			t.Fatalf("%s: %q, %v", tc.path, body, err)
		}
		if tc.path == "" && strings.Join(res.Header.Values("Content-Security-Policy"), ",") != "script-src 'self'" {
			t.Fatal("lost product policy or retained sandbox")
		}
	}
	stream := call("GET", "stream", "", 200)
	defer stream.Body.Close()
	first := make([]byte, 5)
	if _, err := io.ReadFull(stream.Body, first); err != nil || string(first) != "first" {
		t.Fatal("buffered the stream", err)
	}
	close(finish)
	if last, err := io.ReadAll(stream.Body); err != nil || string(last) != "last" {
		t.Fatal("missing stream end", err)
	}
	origin := "http://" + local.Host
	socket := func(from string) (*websocket.Conn, error) {
		cfg, _ := websocket.NewConfig("ws://"+local.Host+"/ws", from)
		conn, err := dial(ctx, "", "")
		if err != nil {
			return nil, err
		}
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		ws, err := websocket.NewClient(cfg, conn)
		if err != nil {
			conn.Close()
		}
		return ws, err
	}
	if other, err := socket(front.URL); err == nil {
		other.Close()
		t.Fatal("foreign socket origin accepted")
	}
	ws, err := socket(origin)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	echoMessage(t, ws)
	restAChange(t, "release preview", f.previews.ReleasePreview, &web.ReleasePreviewRequest{Id: frame.Id})
	ws.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := ws.Read(first); err == nil {
		t.Fatal("release kept the socket open")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal(err)
	}
	call("GET", "", "", 404).Body.Close()
}
