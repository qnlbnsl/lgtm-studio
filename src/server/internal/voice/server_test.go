package voice

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

func TestCallRequiresAuthenticatedUpgrade(t *testing.T) {
	t.Parallel()
	h := New(nil, nil, nil, t.Context())
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/lgtm.v1.Voice/Call", nil))
	if rr.Code != http.StatusUnauthorized {
		t.Fatal(rr.Code)
	}
	for _, id := range []string{"", "studio-mcp", "thirdparty", "https://untrusted.example"} {
		if _, _, err := provider(id); err == nil {
			t.Errorf("allowed %q", id)
		}
	}
}

func TestProviderRefusal(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]string{401: "key", 403: "access", 429: "limit", 503: "unavailable", 307: "refused"} {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				t.Error("provider redirect was followed")
			}
			if r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Values("Origin") != nil || r.Header.Values("Cookie") != nil {
				t.Error("expected only the provider credential, without a browser origin or cookies")
			}
			w.Header().Set("Location", "/never-follow")
			http.Error(w, "sensitive test-key", status)
		}))
		_, err := dialProvider(t.Context(), "ws"+strings.TrimPrefix(target.URL, "http"), "test-key")
		target.Close()
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "test-key") {
			t.Errorf("status %d returned %v", status, err)
		}
	}
}

func TestProviderRequiresTrustedCertificate(t *testing.T) {
	t.Parallel()
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("sent credentials to an untrusted server")
	}))
	defer target.Close()
	_, err := dialProvider(t.Context(), "wss"+strings.TrimPrefix(target.URL, "https"), "test-key")
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("untrusted server returned %v", err)
	}
}

func TestProviderTimeout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := dialProvider(ctx, "ws://127.0.0.1", "test-key")
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expired deadline returned %v", err)
	}
}

func TestCancelProviderHandshake(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	defer target.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := dialProvider(ctx, "ws"+strings.TrimPrefix(target.URL, "http"), "test-key")
		result <- err
	}()
	select {
	case <-started:
		cancel()
	case <-ctx.Done():
		t.Fatal("no request")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(testtime.Prompt(t, time.Second)):
		t.Fatal("handshake continued after hangup")
	}
}
