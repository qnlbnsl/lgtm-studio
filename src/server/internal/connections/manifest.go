package connections

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	createdPath    = "/github/app/created"
	installedPath  = "/github/app/installed"
	authorizedPath = "/github/app/authorized"
	stateLifetime  = time.Hour
)

var (
	errStateMismatch = store.NewDomainError("GitHub's answer did not match this server.")
	errStateExpired  = store.NewDomainError("GitHub's answer expired.")
	errAppExists     = store.NewDomainError("This account already has a GitHub App. Remove it before creating another.")
)

type appManifest struct {
	Name                  string            `json:"name"`
	URL                   string            `json:"url"`
	RedirectURL           string            `json:"redirect_url"`
	SetupURL              string            `json:"setup_url"`
	CallbackURLs          []string          `json:"callback_urls"`
	SetupOnUpdate         bool              `json:"setup_on_update"`
	RequestOAuthOnInstall bool              `json:"request_oauth_on_install"`
	Public                bool              `json:"public"`
	Permissions           map[string]string `json:"default_permissions"`
	Events                []string          `json:"default_events"`
}

// StartGitHubApp prepares the private App's manifest and a one-use state.
func (s *Service) StartGitHubApp(ctx context.Context, req *connect.Request[webv1.StartGitHubAppRequest]) (*connect.Response[webv1.StartGitHubAppResponse], error) {
	organization := strings.TrimSpace(req.Msg.GetOrganization())
	if organization != "" && !loginPattern.MatchString(organization) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidLogin)
	}
	var account, address, state string
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		address, err = s.returnAddress(ctx, tx)
		if err != nil {
			return err
		}
		if address == "" {
			return store.NewDomainError("Set the service's public address before creating a GitHub App.")
		}
		account = organization
		if account == "" {
			err := tx.QueryRow(ctx, `
SELECT coalesce((SELECT login FROM github_accounts WHERE kind = 'personal'
ORDER BY connected_at, login_key LIMIT 1), 'personal')`).Scan(&account)
			if err != nil {
				return err
			}
		}
		state, err = s.newState(ctx, tx, organization, nil)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	address = strings.TrimRight(address, "/")
	name := "lgtm-studio-" + account
	manifest, err := json.Marshal(appManifest{
		Name: name[:min(len(name), 34)], URL: address,
		RedirectURL: address + createdPath, SetupURL: address + installedPath,
		CallbackURLs:  []string{address + authorizedPath},
		SetupOnUpdate: true, RequestOAuthOnInstall: true,
		// The account permissions "Email addresses" (read) and "SSH signing keys" (read and write)
		// let the sign-in read the author's verified address and register the machines' signing
		// keys. GitHub names them emails and git_signing_ssh_public_keys, as GET /apps/{slug}
		// reports them, although the OpenAPI description lists email_addresses.
		//
		// Agents also watch a pull request's checks and re-run its workflows, and they work from
		// issues: "Checks" and "Commit statuses" (read) show the checks, "Actions" (read and write)
		// reads logs and re-runs jobs, and "Issues" (read and write) reads, links and closes issues.
		//
		// The owner decided on 2026-12-08 that agents also manage a repository's settings for its
		// workflows: "Secrets", "Variables" and "Environments" (read and write). GitHub never returns
		// a secret's value, so an agent sees only names. "Repository creation" (write) lets the
		// general chat create repositories and fork them. "Administration", "Deployments" and the
		// three kinds of security alert (read) explain refused pushes, deploys and alerts. GitHub
		// names the Variables and Repository creation permissions actions_variables and
		// repository_creation, as GET /apps/{slug} reports them; the OpenAPI description lists neither.
		Permissions: map[string]string{
			"contents": "write", "pull_requests": "write", "workflows": "write", "metadata": "read",
			"emails": "read", "git_signing_ssh_public_keys": "write",
			"checks": "read", "statuses": "read", "actions": "write", "issues": "write",
			"secrets": "write", "actions_variables": "write", "environments": "write",
			"repository_creation": "write", "administration": "read", "deployments": "read",
			"vulnerability_alerts": "read", "security_events": "read", "secret_scanning_alerts": "read",
		},
		Events: []string{},
	})
	if err != nil {
		return nil, publicError(err)
	}
	path := "/settings/apps/new"
	if organization != "" {
		path = "/organizations/" + organization + path
	}
	return connect.NewResponse(&webv1.StartGitHubAppResponse{
		PostAddress: s.web.base + path + "?" + url.Values{"state": {state}}.Encode(), Manifest: string(manifest),
	}), nil
}

// returnAddress is the origin that GitHub sends the browser back to: the plain page that made the
// call, where the owner is signed in, or else the public address.
func (s *Service) returnAddress(ctx context.Context, tx *store.Tx) (string, error) {
	if s.pageOrigin != nil {
		if origin, ok := s.pageOrigin(ctx); ok {
			return origin, nil
		}
	}
	return settings.PublicAddress(ctx, tx, s.publicAddress)
}

type appState struct {
	organization string
	appID        *int64
}

func (s *Service) newState(ctx context.Context, tx *store.Tx, organization string, appID *int64) (string, error) {
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", err
	}
	state := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(state))
	now := s.now()
	if _, err := tx.Exec(ctx, `DELETE FROM github_app_states WHERE expires_at <= $1`, now.Add(-stateLifetime)); err != nil {
		return "", err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO github_app_states (digest, organization, expires_at, app_id) VALUES ($1, $2, $3, $4)`,
		digest[:], organization, now.Add(stateLifetime), appID)
	return state, err
}

func (s *Service) takeState(ctx context.Context, state string, forApp bool) (appState, error) {
	var result appState
	if len(state) != base64.RawURLEncoding.EncodedLen(32) {
		return result, errStateMismatch
	}
	digest := sha256.Sum256([]byte(state))
	var expiry time.Time
	var found bool
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		err := tx.QueryRow(ctx, `
DELETE FROM github_app_states WHERE digest = $1 AND (app_id IS NOT NULL) = $2
RETURNING organization, expires_at, app_id`, digest[:], forApp).Scan(&result.organization, &expiry, &result.appID)
		found = err == nil
		if isNoRows(err) {
			return nil
		}
		return err
	})
	switch {
	case err != nil:
		return appState{}, err
	case !found:
		return appState{}, errStateMismatch
	case !s.now().Before(expiry):
		return appState{}, errStateExpired
	}
	return result, nil
}
