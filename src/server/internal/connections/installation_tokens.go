package connections

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
)

var errRepoOutsideInstallation = errors.New("The repository is outside the installation.")

type pushCredential struct {
	token          string
	expiresAt      time.Time
	installationID *int64
}

type installationCacheKey struct {
	id         int64
	repository string
}

func (s *Service) signApp(keys appSecrets, clientID string) (string, error) {
	raw := []byte(keys.PrivateKey)
	defer clear(raw)
	key, err := rsaPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return appJWT(key, clientID, s.now())
}

func (s *Service) mintInstallationToken(ctx context.Context, app gitHubApp, keys appSecrets, id int64, repository string) (pushCredential, error) {
	jwt, err := s.signApp(keys, app.clientID)
	if err != nil {
		return pushCredential{}, err
	}
	request := struct {
		Repositories []string          `json:"repositories,omitempty"`
		Permissions  map[string]string `json:"permissions"`
	}{Permissions: map[string]string{"metadata": "read"}}
	if repository != "" {
		request.Repositories = []string{repository}
		request.Permissions = map[string]string{"contents": "write", "pull_requests": "write", "workflows": "write"}
	}
	var reply struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	path := "/app/installations/" + strconv.FormatInt(id, 10) + "/access_tokens"
	if err := s.github.post(ctx, jwt, path, request, &reply); err != nil {
		var status *gitHubStatus
		if repository != "" && errors.As(err, &status) && !status.rateLimited() &&
			(status.code == http.StatusUnprocessableEntity || status.code == http.StatusForbidden) {
			return pushCredential{}, errRepoOutsideInstallation
		}
		return pushCredential{}, err
	}
	if !validToken(reply.Token) || !validGitHubExpiry(reply.ExpiresAt, s.now()) {
		return pushCredential{}, errGitHubReply
	}
	return pushCredential{token: reply.Token, expiresAt: reply.ExpiresAt}, nil
}

// installationCredential runs under the App's row lock. That lock serializes cache misses
// for the App without blocking requests for other installations.
func (s *Service) installationCredential(ctx context.Context, app gitHubApp, name string) (pushCredential, error) {
	key := installationCacheKey{app.installationID, strings.ToLower(name)}
	s.cacheMu.Lock()
	now := s.now()
	for key, entry := range s.installationCache {
		if !entry.expiresAt.After(now.Add(renewWithin)) {
			delete(s.installationCache, key)
		}
	}
	cached, found := s.installationCache[key]
	s.cacheMu.Unlock()
	if found {
		return cached, nil
	}
	keys, err := s.readAppSecrets(ctx, app.id)
	if err != nil {
		return pushCredential{}, err
	}
	minted, err := s.mintInstallationToken(ctx, app, keys, app.installationID, name)
	if err != nil {
		return pushCredential{}, err
	}
	s.cacheMu.Lock()
	s.installationCache[key] = minted
	s.cacheMu.Unlock()
	return minted, nil
}

func (s *Service) forgetInstallation(id int64) {
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	for key := range s.installationCache {
		if key.id == id {
			delete(s.installationCache, key)
		}
	}
}

// rateLimitError passes the bounded wait to the client, so a rate limit holds no database lock.
func (s *Service) rateLimitError(err error) *connect.Error {
	var status *gitHubStatus
	if !errors.As(err, &status) || !status.rateLimited() {
		return nil
	}
	const maximum = 15 * time.Minute
	now := s.now()
	wait := maximum
	switch {
	case status.retryAfter != "":
		if seconds, err := strconv.ParseInt(status.retryAfter, 10, 64); err == nil && seconds >= 0 {
			wait = time.Duration(min(seconds, int64(maximum/time.Second))) * time.Second
		} else if at, err := http.ParseTime(status.retryAfter); err == nil {
			wait = at.Sub(now)
		}
	case status.reset != "":
		if seconds, err := strconv.ParseInt(status.reset, 10, 64); err == nil {
			wait = time.Unix(seconds, 0).Sub(now)
		}
	}
	wait = min(maximum, max(0, wait))
	refusal := connect.NewError(connect.CodeResourceExhausted, errors.New("GitHub's rate limit stopped the push."))
	refusal.Meta().Set("Retry-After", strconv.FormatInt(int64((wait+time.Second-1)/time.Second), 10))
	return refusal
}
