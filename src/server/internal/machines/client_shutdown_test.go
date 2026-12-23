package machines

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Keep certificate and authority verification pointed at the selected address.
// Only the TCP dial goes to an ephemeral port on loopback.
func TestClientAccessDrainsEncryptedRequests(t *testing.T) {
	t.Parallel()
	for _, force := range []bool{false, true} {
		name := "finish"
		if force {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			type requestKey struct{}
			requests, cancelRequests := context.WithCancel(context.WithValue(ctx, requestKey{}, true))
			defer cancelRequests()
			var endpoint atomic.Value
			a := FixtureClientAccess(t, t.TempDir(), &endpoint)
			started := make(chan struct{})
			finish := make(chan struct{})
			stopped := make(chan struct{})
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.ProtoMajor != 2 || r.TLS == nil || r.Context().Value(requestKey{}) != true {
					t.Error("missing TLS, HTTP/2 or shared request context")
				}
				close(started)
				select {
				case <-r.Context().Done():
					if !force {
						t.Error("canceled a request before the drain deadline")
					}
				case <-finish:
					w.WriteHeader(http.StatusNoContent)
				}
				close(stopped)
			})
			if err := a.Start(requests, handler); err != nil {
				t.Fatal(err)
			}
			if err := a.set(testClientAddress); err != nil {
				t.Fatal(err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(a.leaf)
			closing := make(chan struct{})
			a.server.RegisterOnShutdown(func() { close(closing) })
			client := http.Client{Transport: &http.Transport{
				ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: roots},
				DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return new(net.Dialer).DialContext(ctx, network, endpoint.Load().(string))
				},
			}, Timeout: 10 * time.Second}
			defer client.CloseIdleConnections()
			result := make(chan error, 1)
			go func() {
				response, err := client.Post(testClientAddress, "application/octet-stream", nil)
				if err == nil {
					response.Body.Close()
					if response.StatusCode != http.StatusNoContent {
						err = errors.New("missing upload acknowledgement")
					}
				}
				result <- err
			}()
			select {
			case <-started:
			case err := <-result:
				t.Fatalf("request failed: %v", err)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			drain, expire := context.WithCancel(ctx)
			defer expire()
			drained := make(chan error, 1)
			go func() { drained <- a.Shutdown(drain) }()
			select {
			case <-closing:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := a.set(testClientAddress); err != errAccessState {
				t.Fatal("reopened a draining listener")
			}
			if force {
				expire()
			} else {
				close(finish)
			}
			err := <-drained
			if force && !errors.Is(err, context.Canceled) || !force && err != nil {
				t.Fatalf("shutdown: %v", err)
			}
			cancelRequests()
			a.Close()
			select {
			case <-stopped:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := <-result; (err != nil) != force {
				t.Fatalf("client result: %v", err)
			}
		})
	}
}

func TestClientAccessCurlTrustsOnlyGeneratedCertificateAndPin(t *testing.T) {
	t.Parallel()
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl unavailable")
	}
	var endpoint atomic.Value
	a := FixtureClientAccess(t, t.TempDir(), &endpoint)
	var calls atomic.Int32
	if err := a.Start(t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = w.Write([]byte("installer fixture"))
	})); err != nil {
		t.Fatal(err)
	}
	if err := a.set(testClientAddress); err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "leaf.pem")
	if err := os.WriteFile(ca, publicCertificate(a.leaf), 0600); err != nil {
		t.Fatal(err)
	}
	fetch := func(pin []byte) ([]byte, error) {
		destination := strings.TrimPrefix(testClientAddress, "https://") + ":" + endpoint.Load().(string)
		return exec.CommandContext(t.Context(), curl, "-qfsS", "--noproxy", "*", "--max-time", "5",
			"--connect-to", destination, "--cacert", ca, "--pinnedpubkey", "sha256//"+base64.StdEncoding.EncodeToString(pin),
			testClientAddress+"/install/lgtm-runner.sh").CombinedOutput()
	}
	if _, err := fetch(make([]byte, sha256.Size)); err == nil || calls.Load() != 0 {
		t.Fatal("a wrong pin reached the installer")
	}
	if out, err := fetch(clientPin(a.leaf)); err != nil || !bytes.Equal(out, []byte("installer fixture")) || calls.Load() != 1 {
		t.Fatalf("verified download: %v %s", err, out)
	}
}
