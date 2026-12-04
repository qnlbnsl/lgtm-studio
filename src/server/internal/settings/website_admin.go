package settings

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// WebsiteAdminSocket is private to the server container.
	WebsiteAdminSocket  = "/tmp/lgtm-website-admin/socket"
	websiteAdminTimeout = 8 * time.Second
)

// WebsiteAdminRequest is accepted only on the local deployment socket.
type WebsiteAdminRequest struct {
	Credential string          `json:"credential"`
	Receipt    *WebsiteReceipt `json:"receipt,omitempty"`
}

// WebsiteAdminDigest returns the stored verifier of a deployment credential.
func WebsiteAdminDigest(credential string) string {
	sum := sha256.Sum256([]byte(credential))
	return hex.EncodeToString(sum[:])
}

// WebsiteAdminHandler exposes only the website state and the authenticated host receipt.
func (s *Service) WebsiteAdminHandler(digest string) (http.Handler, error) {
	if _, err := hex.DecodeString(digest); err != nil || len(digest) != sha256.Size*2 {
		return nil, store.NewDomainError("The website deployment credential verifier is invalid.")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/website-access" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var command WebsiteAdminRequest
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&command) != nil || decoder.Decode(new(any)) != io.EOF {
			http.Error(w, "Invalid website deployment request.", http.StatusBadRequest)
			return
		}
		if subtle.ConstantTimeCompare([]byte(WebsiteAdminDigest(command.Credential)), []byte(digest)) != 1 {
			http.Error(w, "Invalid website deployment credential.", http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), websiteAdminTimeout)
		defer cancel()
		if command.Receipt != nil {
			if err := s.ApplyWebsiteAccess(ctx, *command.Receipt); err != nil {
				http.Error(w, "The website apply receipt was not confirmed.", http.StatusConflict)
				return
			}
		}
		access, err := s.ReadWebsiteAccess(ctx)
		if err != nil {
			http.Error(w, "Website deployment settings are unavailable.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(access)
	}), nil
}

// OpenWebsiteAdmin starts the local socket. The caller owns the returned server.
func (s *Service) OpenWebsiteAdmin(ctx context.Context, digest string) (*http.Server, error) {
	handler, err := s.WebsiteAdminHandler(digest)
	if err != nil {
		return nil, err
	}
	if err := os.Mkdir(filepath.Dir(WebsiteAdminSocket), 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	listener, err := net.Listen("unix", WebsiteAdminSocket)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(WebsiteAdminSocket, 0600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	server := &http.Server{
		Handler: handler, ReadTimeout: websiteAdminTimeout, WriteTimeout: websiteAdminTimeout,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() { _ = server.Serve(listener) }()
	return server, nil
}
