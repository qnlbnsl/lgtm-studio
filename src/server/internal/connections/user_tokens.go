package connections

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const renewWithin = 10 * time.Minute

var errOwnerAuthorization = errors.New("GitHub refused the owner's authorization.")

type ownerTokens struct {
	Token            string    `json:"token"`
	ExpiresAt        time.Time `json:"expires_at"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
}

func (s *Service) exchangeOwnerToken(ctx context.Context, clientID, clientSecret string, form url.Values) (ownerTokens, error) {
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)
	var reply struct {
		Token          string `json:"access_token"`
		Seconds        int64  `json:"expires_in"`
		RefreshToken   string `json:"refresh_token"`
		RefreshSeconds int64  `json:"refresh_token_expires_in"`
		Error          string `json:"error"`
	}
	err := s.web.do(ctx, http.MethodPost, "", "/login/oauth/access_token", "application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()), maxUserBytes, &reply)
	if hasGitHubStatus(err, 400, 401, 404, 422) {
		return ownerTokens{}, errOwnerAuthorization
	}
	if err != nil {
		return ownerTokens{}, err
	}
	if reply.Error != "" {
		switch reply.Error {
		case "bad_refresh_token", "bad_verification_code", "incorrect_client_credentials", "invalid_grant", "expired_token", "access_denied":
			return ownerTokens{}, errOwnerAuthorization
		default:
			return ownerTokens{}, errGitHub
		}
	}
	const yearInSeconds = 366 * 24 * 60 * 60
	if !validToken(reply.Token) || !validToken(reply.RefreshToken) ||
		reply.Seconds <= 0 || reply.Seconds > yearInSeconds || reply.RefreshSeconds <= 0 || reply.RefreshSeconds > yearInSeconds {
		return ownerTokens{}, errGitHubReply
	}
	now := s.now()
	return ownerTokens{
		Token: reply.Token, ExpiresAt: now.Add(time.Duration(reply.Seconds) * time.Second),
		RefreshToken: reply.RefreshToken, RefreshExpiresAt: now.Add(time.Duration(reply.RefreshSeconds) * time.Second),
	}, nil
}

// ownerCredential is called with the App and account rows locked against authorization,
// disconnect, and any other request that could spend the refresh token.
func (s *Service) ownerCredential(ctx context.Context, tx *store.Tx, app gitHubApp, repository string) (pushCredential, error) {
	if !app.ownerAuthorized {
		return pushCredential{}, errOwnerAuthorization
	}
	raw, found, err := s.secrets.ReadSecret(ctx, ownerSecretName(app.id))
	defer clear(raw)
	if err != nil {
		return pushCredential{}, errVault
	}
	var tokens ownerTokens
	if !found || json.Unmarshal(raw, &tokens) != nil || !validToken(tokens.Token) || !validToken(tokens.RefreshToken) {
		return pushCredential{}, errOwnerAuthorization
	}
	now := s.now()
	if !tokens.ExpiresAt.After(now.Add(renewWithin)) {
		if !tokens.RefreshExpiresAt.After(now) {
			return pushCredential{}, errOwnerAuthorization
		}
		keys, err := s.readAppSecrets(ctx, app.id)
		if err != nil {
			return pushCredential{}, err
		}
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.RefreshToken}}
		tokens, err = s.exchangeOwnerToken(ctx, app.clientID, keys.ClientSecret, form)
		if err != nil {
			return pushCredential{}, err
		}
		// GitHub consumes the old refresh token on exchange. Finish persisting the replacement
		// even if the requester disconnects after GitHub has replied.
		write, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
		err = s.writeAppSecret(write, ownerSecretName(app.id), tokens)
		cancel()
		if err != nil {
			return pushCredential{}, err
		}
	}
	if !app.allRepositories {
		found, err := s.ownerCanReach(ctx, app, tokens.Token, repository)
		if err != nil {
			return pushCredential{}, err
		}
		if !found {
			return pushCredential{}, errRepoOutsideInstallation
		}
	}
	expiry := tokens.ExpiresAt
	if hour := now.Add(time.Hour); hour.Before(expiry) {
		expiry = hour
	}
	return pushCredential{token: tokens.Token, expiresAt: expiry}, nil
}

func (s *Service) ownerCanReach(ctx context.Context, app gitHubApp, token, repository string) (bool, error) {
	path := "/user/installations/" + strconv.FormatInt(app.installationID, 10) + "/repositories"
	for page := 1; page <= maxGitHubPage; page++ {
		repos, count, err := s.installationRepositories(ctx, token, path, page, reposPerPage)
		if hasGitHubStatus(err, http.StatusUnauthorized) {
			return false, errOwnerAuthorization
		}
		if err != nil {
			return false, err
		}
		for _, repo := range repos {
			if strings.EqualFold(repo.FullName, repository) {
				return true, nil
			}
		}
		if uint64(page)*reposPerPage >= uint64(count) || len(repos) < reposPerPage {
			break
		}
	}
	return false, nil
}
