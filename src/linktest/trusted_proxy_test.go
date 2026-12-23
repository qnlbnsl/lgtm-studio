package linktest

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// proxyCaddy is the Caddy image that the deployment tests pin.
const proxyCaddy = "caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0"

// A machine joins through the owner's trusted HTTPS proxy and stays online, as deploy/README.md
// shows the proxy: Caddy forwards over h2c, once at the root and once under a path prefix that it
// strips. The runner trusts the proxy's certificate through the system roots, and its token has no
// pin. The check runs the pinned Caddy image on the host network and skips without Docker.
//
// A process reads the system roots once, and the runner of any earlier case can cause that read.
// The check therefore runs in a process of its own.
func TestMachineOnlineThroughTrustedProxy(t *testing.T) {
	// Serial. This case changes the process environment.
	requirePostgres(t)
	if os.Getenv(trustedProxyProcessVariable) == "" {
		runTrustedProxyProcess(t)
		return
	}
	proxy, roots := startTrustedProxy(t)
	// The proxy and its root come before the server, because a process reads the system roots
	// once. A relay stands between the proxy and the server, whose address comes later.
	var serverHost atomic.Value
	serverHost.Store("127.0.0.1:1")
	relay, _ := forwardTCP(t, "127.0.0.1", func() string { return serverHost.Load().(string) })
	proxy.serve(t, strings.TrimPrefix(relay, "http://"))
	t.Setenv("SSL_CERT_FILE", roots)
	t.Setenv("SSL_CERT_DIR", filepath.Dir(roots))
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	upstream, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal("The fixture's address did not parse.")
	}
	serverHost.Store(upstream.Host)
	page := server.Clients(t)

	for i, address := range []string{proxy.origin, proxy.origin + "/lgtm"} {
		opts := newClient(t, new(diagnostics))
		id := join(t, page, opts, address)
		if saved := savedAddress(t, opts); saved != address {
			t.Fatalf("The runner saved the address %q, want %q.", saved, address)
		}
		approve(t, page, id, fmt.Sprintf("Proxy fixture %d", i+1))
		run := startRunner(t, opts)
		waitForClient(t, page, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
		run.stop(t)
	}
}

// trustedProxyProcessVariable marks the process that runs the check itself.
const trustedProxyProcessVariable = "LGTM_LINKTEST_TRUSTED_PROXY"

// runTrustedProxyProcess runs this check alone in a new process, and takes over its result.
func runTrustedProxyProcess(t *testing.T) {
	t.Helper()
	args := []string{"-test.run=^" + t.Name() + "$", "-test.v", "-test.count=1"}
	if deadline, ok := t.Deadline(); ok {
		args = append(args, "-test.timeout="+time.Until(deadline).String())
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = append(os.Environ(), trustedProxyProcessVariable+"=1")
	output, err := cmd.CombinedOutput()
	switch {
	case err != nil:
		t.Fatalf("The check failed in its own process (%v):\n%s", err, output)
	case strings.Contains(string(output), "--- SKIP: "+t.Name()):
		t.Skipf("The check skipped in its own process:\n%s", output)
	case !strings.Contains(string(output), "--- PASS: "+t.Name()):
		t.Fatalf("The check did not run in its own process:\n%s", output)
	}
}

type trustedProxy struct {
	container, folder, origin string
	port                      int
}

// startTrustedProxy starts Caddy with its internal authority for localhost on a free port of the
// host, and returns a file that holds the authority's root.
func startTrustedProxy(t *testing.T) (*trustedProxy, string) {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		t.Skip("Docker is not installed, so the trusted proxy cannot run.")
	}
	if exec.Command("docker", "image", "inspect", proxyCaddy).Run() != nil {
		t.Skip("The pinned Caddy image is not on this computer, so the trusted proxy cannot run.")
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	folder := t.TempDir()
	// The container's user reads the configuration.
	if err := os.Chmod(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	p := &trustedProxy{
		container: fmt.Sprintf("lgtm-linktest-proxy-%d-%d", os.Getpid(), port), folder: folder, port: port,
		origin: fmt.Sprintf("https://localhost:%d", port),
	}
	return p, filepath.Join(folder, "roots", "root.crt")
}

// serve writes the documented proxy for upstream, starts it and waits for its certificate.
func (p *trustedProxy) serve(t *testing.T, upstream string) {
	t.Helper()
	route := fmt.Sprintf("reverse_proxy h2c://%s {\n\t\t\tflush_interval -1\n\t\t}", upstream)
	config := fmt.Sprintf(`{
	admin off
	auto_https disable_redirects
	skip_install_trust
	persist_config off
}

https://localhost:%d {
	tls internal
	handle_path /lgtm/* {
		%s
	}
	handle {
		%s
	}
}
`, p.port, route, route)
	file := filepath.Join(p.folder, "Caddyfile")
	// The container's user reads the file, whatever the test's umask is.
	if err := os.WriteFile(file, []byte(config), 0o644); err != nil || os.Chmod(file, 0o644) != nil {
		t.Fatal("The proxy's configuration could not be written.")
	}
	run := exec.Command("docker", "run", "-d", "--name", p.container, "--network", "host",
		"--user", "10003:10003", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges:true",
		"--tmpfs", "/tmp", "-e", "XDG_DATA_HOME=/tmp", "-e", "XDG_CONFIG_HOME=/tmp",
		"-v", file+":/etc/caddy/Caddyfile:ro", proxyCaddy)
	if out, err := run.CombinedOutput(); err != nil {
		t.Skipf("The trusted proxy did not start on the host network: %v: %s", err, strings.TrimSpace(string(out)))
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = exec.CommandContext(ctx, "docker", "rm", "-f", p.container).Run()
	})

	roots := filepath.Join(p.folder, "roots")
	if err := os.Mkdir(roots, 0o700); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(fixtureWait(t, 20*time.Second))
	for {
		root, err := exec.Command("docker", "exec", p.container, "cat", "/tmp/caddy/pki/authorities/local/root.crt").Output()
		if err == nil && len(root) > 0 {
			if err := os.WriteFile(filepath.Join(roots, "root.crt"), root, 0o600); err != nil {
				t.Fatal(err)
			}
			conn, err := tls.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", p.port), &tls.Config{ServerName: "localhost", InsecureSkipVerify: true})
			if err == nil {
				_ = conn.Close()
				return
			}
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command("docker", "logs", "--tail", "5", p.container).CombinedOutput()
			t.Fatalf("The trusted proxy did not serve its certificate in time: %s", logs)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
