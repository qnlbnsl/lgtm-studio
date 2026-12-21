package vault_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/vaulttest"
)

const secretValue = "fixture-github-token-value"

// TestNamedSecretRoundTrip writes, replaces, reads and deletes a named secret through the fixture
// that the server's own tests use.
func TestNamedSecretRoundTrip(t *testing.T) {
	t.Parallel()
	address, file := vaulttest.Start(t, fixtureSeed)
	c := openClient(t, address, file)
	ctx := t.Context()
	const name = "github/octo-cat"

	if _, found, err := c.ReadSecret(ctx, name); err != nil || found {
		t.Fatal("A secret that was never written must read as absent without an error.")
	}
	if err := c.WriteSecret(ctx, name, []byte("first")); err != nil {
		t.Fatal("WriteSecret failed on the fixture.")
	}
	if err := c.WriteSecret(ctx, name, []byte(secretValue)); err != nil {
		t.Fatal("A second WriteSecret of the same name must replace the value.")
	}
	value, found, err := c.ReadSecret(ctx, name)
	if err != nil || !found || string(value) != secretValue {
		t.Fatal("ReadSecret did not return the latest written value.")
	}
	if _, found, err := c.ReadSecret(ctx, "github/other"); err != nil || found {
		t.Fatal("Another name must not read the value of the first.")
	}
	if err := c.DeleteSecret(ctx, name); err != nil {
		t.Fatal("DeleteSecret failed on the fixture.")
	}
	if _, found, err := c.ReadSecret(ctx, name); err != nil || found {
		t.Fatal("A deleted secret must read as absent.")
	}
	if err := c.DeleteSecret(ctx, name); err != nil {
		t.Fatal("Deleting a name without a value must not be an error.")
	}
}

// TestNamedSecretNames refuses a name outside the allowed form before any request is sent,
// and never lets a name reach the signing key.
func TestNamedSecretNames(t *testing.T) {
	t.Parallel()
	wire := startSecretWire(t, func(w http.ResponseWriter, _ *http.Request) {
		t.Error("A refused name reached OpenBao.")
		w.WriteHeader(http.StatusInternalServerError)
	})
	c := wire.open(t)
	ctx := t.Context()
	for _, name := range []string{
		"", "/github/x", "github/", "github//x", "github/../x", "github/./x",
		"GitHub/x", "github/x y", "github/x%2f", "github/x?y", "github/x#y", "github/x\x00",
		"github/ü", "link/signing-key", "link/other", strings.Repeat("a", 257),
	} {
		if err := c.WriteSecret(ctx, name, []byte(secretValue)); !errors.Is(err, vault.ErrSecretName) {
			t.Errorf("WriteSecret accepted the name %q.", name)
		}
		if _, _, err := c.ReadSecret(ctx, name); !errors.Is(err, vault.ErrSecretName) {
			t.Errorf("ReadSecret accepted the name %q.", name)
		}
		if err := c.DeleteSecret(ctx, name); !errors.Is(err, vault.ErrSecretName) {
			t.Errorf("DeleteSecret accepted the name %q.", name)
		}
	}
	if calls := wire.calls(); len(calls) != 0 {
		t.Errorf("Refused names sent %d requests, want none.", len(calls))
	}
}

// TestNamedSecretWire checks the paths, the methods, the body and the token of each call, and the
// handling of every reply that is not a success.
func TestNamedSecretWire(t *testing.T) {
	t.Parallel()
	const name = "github/octo-cat"
	const dataPath = "/v1/lgtm/data/server/" + name
	const metadataPath = "/v1/lgtm/metadata/server/" + name

	t.Run("requests", func(t *testing.T) {
		t.Parallel()
		var mu sync.Mutex
		var written []byte
		wire := startSecretWire(t, func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method == http.MethodPost && r.URL.Path == dataPath:
				var doc struct {
					Data map[string]string `json:"data"`
				}
				decoder := json.NewDecoder(r.Body)
				decoder.DisallowUnknownFields()
				if decoder.Decode(&doc) != nil || len(doc.Data) != 1 {
					t.Error("A secret write must send exactly one data field.")
				}
				value, err := base64.StdEncoding.DecodeString(doc.Data["value_b64"])
				if err != nil {
					t.Error("A secret write must send the value in standard base64.")
				}
				mu.Lock()
				written = value
				mu.Unlock()
				fmt.Fprint(w, `{"data":{"version":1}}`)
			case r.Method == http.MethodGet && r.URL.Path == dataPath:
				mu.Lock()
				encoded := base64.StdEncoding.EncodeToString(written)
				mu.Unlock()
				fmt.Fprintf(w, `{"data":{"data":{"value_b64":%q},"metadata":{"version":1}}}`, encoded)
			case r.Method == http.MethodDelete && r.URL.Path == metadataPath:
				w.WriteHeader(http.StatusNoContent)
			default:
				t.Errorf("Unexpected OpenBao request %s %s.", r.Method, r.URL.Path)
				w.WriteHeader(http.StatusNotFound)
			}
		})
		c := wire.open(t)
		value := []byte{0, 1, 0xfe, 0xff}
		if err := c.WriteSecret(t.Context(), name, value); err != nil {
			t.Fatal("WriteSecret failed.")
		}
		got, found, err := c.ReadSecret(t.Context(), name)
		if err != nil || !found || !bytes.Equal(got, value) {
			t.Fatal("ReadSecret did not return the binary value that was written.")
		}
		if err := c.DeleteSecret(t.Context(), name); err != nil {
			t.Fatal("DeleteSecret failed on 204.")
		}
		assertMethods(t, wire.calls(), loginRequest,
			"POST "+dataPath, "GET "+dataPath, "DELETE "+metadataPath)
	})

	for _, scenario := range []struct {
		name   string
		status int
		body   string
	}{
		{"forbidden", http.StatusForbidden, `{"errors":["` + sensitiveBody + `"]}`},
		{"sealed", http.StatusServiceUnavailable, `{"errors":["` + sensitiveBody + `"]}`},
		{"malformed_success", http.StatusOK, `{"data":{"data":{"other":"` + sensitiveBody + `"}}}`},
		{"not_base64", http.StatusOK, `{"data":{"data":{"value_b64":"` + sensitiveBody + `!"}}}`},
		{"redirect", http.StatusTemporaryRedirect, ``},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			wire := startSecretWire(t, func(w http.ResponseWriter, r *http.Request) {
				if scenario.status == http.StatusTemporaryRedirect {
					w.Header().Set("Location", "http://127.0.0.1:1/elsewhere")
				}
				w.WriteHeader(scenario.status)
				io.WriteString(w, scenario.body)
			})
			c := wire.open(t)
			value, found, err := c.ReadSecret(t.Context(), name)
			if !errors.Is(err, vault.ErrUnavailable) || found || value != nil {
				t.Error("ReadSecret must report ErrUnavailable and no value for this reply.")
			}
			if scenario.status != http.StatusOK {
				if err := c.WriteSecret(t.Context(), name, []byte(secretValue)); !errors.Is(err, vault.ErrUnavailable) {
					t.Error("WriteSecret must report ErrUnavailable for this reply.")
				} else {
					assertRedacted(t, err, secretValue)
				}
				if err := c.DeleteSecret(t.Context(), name); !errors.Is(err, vault.ErrUnavailable) {
					t.Error("DeleteSecret must report ErrUnavailable for this reply.")
				}
			}
			if err != nil {
				assertRedacted(t, err, secretValue)
			}
		})
	}

	t.Run("absent_with_metadata", func(t *testing.T) {
		t.Parallel()
		// A soft-deleted entry answers 404 with its metadata. It holds no value.
		wire := startSecretWire(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"data":{"data":null,"metadata":{"version":2,"deletion_time":"2026-12-01T00:00:00Z"}}}`)
		})
		if _, found, err := wire.open(t).ReadSecret(t.Context(), name); err != nil || found {
			t.Error("A deleted entry must read as absent.")
		}
	})

	t.Run("delete_absent", func(t *testing.T) {
		t.Parallel()
		wire := startSecretWire(t, func(w http.ResponseWriter, _ *http.Request) {
			replyAbsent(w)
		})
		if err := wire.open(t).DeleteSecret(t.Context(), name); err != nil {
			t.Error("DeleteSecret must accept 404 for a name without a value.")
		}
	})
}

// startSecretWire serves the AppRole login and passes every other request to secret, after it
// checks the token header.
func startSecretWire(t *testing.T, secret func(http.ResponseWriter, *http.Request)) *wireVault {
	t.Helper()
	w := &wireVault{file: credentialFile(t, credentials, 0o400)}
	server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		out.Header().Set("Content-Type", "application/json")
		token := r.Header.Get("X-Vault-Token")
		w.mu.Lock()
		w.requests = append(w.requests, wireRequest{method: r.Method, path: r.URL.Path, token: token})
		if r.URL.Path == loginPath {
			w.logins++
		}
		number := w.logins
		w.mu.Unlock()
		if r.URL.RawQuery != "" {
			t.Error("The vault request had an unexpected query string.")
		}
		if r.Method == http.MethodPost && r.URL.Path == loginPath {
			replyLogin(out, number, 900)
			return
		}
		if !strings.HasPrefix(token, tokenPrefix) {
			t.Error("The secret request did not use the AppRole token header.")
		}
		secret(out, r)
	}))
	t.Cleanup(server.Close)
	w.address = server.URL
	return w
}
