// Package vaulttest supplies a loopback OpenBao fixture with a persisted key and named secrets.
package vaulttest

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const (
	secretData     = "/v1/lgtm/data/server/github/"
	secretMetadata = "/v1/lgtm/metadata/server/github/"
)

// Start serves a single AppRole and the same signing seed for every authorized read.
// It also keeps named secrets under github/ in memory, on the paths that the server's policy
// grants: write and read of the data path, and deletion of the metadata path.
func Start(t testing.TB, seed [32]byte) (address string, credentialFile string) {
	t.Helper()
	const role = "fixture-role"
	const secret = "fixture-secret"
	const token = "fixture-batch-token"

	credentialFile = filepath.Join(t.TempDir(), "openbao.json")
	if err := os.WriteFile(credentialFile, []byte(`{"role_id":"`+role+`","secret_id":"`+secret+`"}`+"\n"), 0o400); err != nil {
		t.Fatal("The OpenBao fixture credential could not be written.")
	}

	var mu sync.Mutex
	secrets := map[string]string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		secretPath := strings.HasPrefix(r.URL.Path, secretData) || strings.HasPrefix(r.URL.Path, secretMetadata)
		if secretPath && r.Header.Get("X-Vault-Token") != token {
			http.Error(w, "Invalid fixture token.", http.StatusForbidden)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/approle/login":
			var credentials map[string]string
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			if err != nil || json.Unmarshal(body, &credentials) != nil ||
				len(credentials) != 2 || credentials["role_id"] != role || credentials["secret_id"] != secret {
				http.Error(w, "Invalid fixture credentials.", http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"auth": map[string]any{
				"client_token": token, "lease_duration": 900, "renewable": false,
			}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/lgtm/data/server/link/signing-key":
			if r.Header.Get("X-Vault-Token") != token {
				http.Error(w, "Invalid fixture token.", http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"data":     map[string]any{"private_seed_b64": base64.StdEncoding.EncodeToString(seed[:])},
				"metadata": map[string]any{"version": 1},
			}})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, secretData):
			var doc struct {
				Data struct {
					Value *string `json:"value_b64"`
				} `json:"data"`
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
			if err != nil || json.Unmarshal(body, &doc) != nil || doc.Data.Value == nil {
				http.Error(w, "Invalid fixture secret.", http.StatusBadRequest)
				return
			}
			mu.Lock()
			secrets[strings.TrimPrefix(r.URL.Path, secretData)] = *doc.Data.Value
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"version": 1}})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, secretData):
			mu.Lock()
			value, ok := secrets[strings.TrimPrefix(r.URL.Path, secretData)]
			mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"data":     map[string]any{"value_b64": value},
				"metadata": map[string]any{"version": 1},
			}})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, secretMetadata):
			mu.Lock()
			delete(secrets, strings.TrimPrefix(r.URL.Path, secretMetadata))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, credentialFile
}
