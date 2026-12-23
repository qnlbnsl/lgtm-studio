package voice

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
	for _, id := range []string{"", "studio-mcp", "studio-grok-voice", "thirdparty", "https://untrusted.example"} {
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
		_, err := signIn(t.Context(), target.URL, "test-key", packet{}, testOffer)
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
	_, err := signIn(t.Context(), target.URL, "test-key", packet{}, testOffer)
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Errorf("untrusted server returned %v", err)
	}
}

func TestProviderTimeout(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := signIn(ctx, "http://127.0.0.1", "test-key", packet{}, testOffer)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expired deadline returned %v", err)
	}
}

func TestCancelProviderHandshake(t *testing.T) {
	t.Parallel()
	started := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The server sees the hangup only after it has read the request.
		_, _ = io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	}))
	defer target.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := signIn(ctx, target.URL, "test-key", packet{}, testOffer)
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

const testOffer = "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 111\r\nm=application 9 UDP/DTLS/SCTP webrtc-datachannel\r\n"

// The server sends the page's offer with its own settings and returns the provider's answer. An
// offer that asks for more than one voice call is refused before the key is read.
func TestSignInExchangesTheOffer(t *testing.T) {
	t.Parallel()
	reply := `{"session":{"id":"live_1"},"transport":{"type":"webrtc","sdp":"v=0 answer"}}`
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var got struct {
			Session   struct{ Model string }
			Transport struct{ Type, SDP string }
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || r.Method != http.MethodPost || got.Session.Model != "fixed" ||
			got.Transport.Type != "webrtc" || got.Transport.SDP != testOffer {
			t.Errorf("The provider got %s %+v, %v", r.Method, got, err)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(reply))
	}))
	defer target.Close()
	call := func() (string, error) {
		return signIn(t.Context(), target.URL, "test-key", packet{"model": "fixed"}, testOffer)
	}
	if answer, err := call(); err != nil || answer != "v=0 answer" {
		t.Fatalf("The sign-in returned %q, %v.", answer, err)
	}
	for _, reply = range []string{`{}`, `{"transport":{"type":"websocket","sdp":"v=0"}}`, `not JSON`} {
		if answer, err := call(); err == nil {
			t.Errorf("The answer %s was accepted as %q.", reply, answer)
		}
	}
	if err := checkOffer(testOffer); err != nil {
		t.Fatal(err)
	}
	for _, offer := range []string{"", "m=audio 9", "v=0\r\nm=audio 9\r\n", testOffer + "m=video 9 UDP/TLS/RTP/SAVPF 96\r\n",
		testOffer + "m=audio 9 UDP/TLS/RTP/SAVPF 111\r\n", testOffer + strings.Repeat("a", maxDescription)} {
		if checkOffer(offer) == nil {
			t.Errorf("The offer %.60q was accepted.", offer)
		}
	}
}
