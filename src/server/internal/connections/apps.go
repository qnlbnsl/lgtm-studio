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

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type gitHubApp struct {
	id, installationID                        int64
	login, loginKey, slug, clientID           string
	refused, ownerAuthorized, allRepositories bool
}

type appSecrets struct {
	PrivateKey   string `json:"private_key"`
	ClientSecret string `json:"client_secret"`
}

func appSecretName(appID int64) string {
	return "github/apps/" + strconv.FormatInt(appID, 10)
}

func ownerSecretName(appID int64) string {
	return appSecretName(appID) + "/owner"
}

func (s *Service) readAppSecrets(ctx context.Context, appID int64) (appSecrets, error) {
	var keys appSecrets
	raw, found, err := s.secrets.ReadSecret(ctx, appSecretName(appID))
	defer clear(raw)
	if err != nil || !found || json.Unmarshal(raw, &keys) != nil ||
		keys.PrivateKey == "" || !validToken(keys.ClientSecret) {
		return appSecrets{}, errVault
	}
	return keys, nil
}

func (s *Service) writeAppSecret(ctx context.Context, name string, value any) error {
	raw, err := json.Marshal(value)
	defer clear(raw)
	if err != nil || s.secrets.WriteSecret(ctx, name, raw) != nil {
		return errVault
	}
	return nil
}

const appSelect = `
SELECT g.app_id, coalesce(g.installation_id, 0), a.login, a.login_key, g.slug, g.client_id,
       a.refused, g.owner_authorized, g.all_repositories
FROM github_apps g JOIN github_accounts a ON a.login_key = g.login_key AND a.via = 'app'
`

func scanApp(row interface{ Scan(...any) error }) (gitHubApp, error) {
	var a gitHubApp
	err := row.Scan(&a.id, &a.installationID, &a.login, &a.loginKey, &a.slug, &a.clientID,
		&a.refused, &a.ownerAuthorized, &a.allRepositories)
	return a, err
}

type manifestConversion struct {
	ID           int64      `json:"id"`
	Slug         string     `json:"slug"`
	ClientID     string     `json:"client_id"`
	ClientSecret string     `json:"client_secret"`
	PrivateKey   string     `json:"pem"`
	Owner        gitHubUser `json:"owner"`
}

func (s *Service) created(ctx context.Context, state, code string) (string, error) {
	flow, err := s.takeState(ctx, state, false)
	if err != nil {
		return "", err
	}
	if !validCallbackCode(code) {
		return "", errStateExpired
	}
	var result manifestConversion
	err = s.github.post(ctx, "", "/app-manifests/"+url.PathEscape(code)+"/conversions", struct{}{}, &result)
	if hasGitHubStatus(err, http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusGone) {
		return "", errStateExpired
	}
	if err != nil {
		return "", err
	}
	if result.ID <= 0 || result.Owner.ID <= 0 || !loginPattern.MatchString(result.Slug) || !loginPattern.MatchString(result.Owner.Login) ||
		!validToken(result.ClientID) || !validToken(result.ClientSecret) {
		return "", errGitHubReply
	}
	kind := "personal"
	if result.Owner.Type == "Organization" {
		kind = "organization"
	}
	if (flow.organization != "" && (kind != "organization" || !strings.EqualFold(flow.organization, result.Owner.Login))) ||
		(flow.organization == "" && kind != "personal") {
		return "", errStateMismatch
	}
	if _, err := rsaPrivateKey([]byte(result.PrivateKey)); err != nil {
		return "", err
	}
	bot, err := s.github.user(ctx, "", "/users/"+url.PathEscape(result.Slug+"[bot]"))
	if err != nil {
		return "", err
	}
	loginKey := strings.ToLower(result.Owner.Login)
	var nextState string
	slug := result.Slug
	var wroteSecret bool
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := lockLogin(ctx, tx, loginKey); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
INSERT INTO github_accounts (login_key, login, via, kind, user_id, connected_at)
VALUES ($1, $2, 'app', $3, NULLIF($4::bigint, 0), $5) ON CONFLICT (login_key, via) DO NOTHING`,
			loginKey, result.Owner.Login, kind, result.Owner.ID, s.now())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			// A registration that stopped before installation can continue with a fresh state.
			var pendingID int64
			err := tx.QueryRow(ctx, `
SELECT app_id, slug FROM github_apps WHERE login_key = $1 AND installation_id IS NULL FOR UPDATE`, loginKey).Scan(&pendingID, &slug)
			if isNoRows(err) {
				return errAppExists
			}
			if err != nil {
				return err
			}
			nextState, err = s.newState(ctx, tx, flow.organization, &pendingID)
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO github_apps (app_id, login_key, slug, client_id, bot_user_id, created_at)
VALUES ($1, $2, $3, $4, $5, $6)`, result.ID, loginKey, result.Slug, result.ClientID, bot.ID, s.now()); err != nil {
			return err
		}
		nextState, err = s.newState(ctx, tx, flow.organization, &result.ID)
		if err != nil {
			return err
		}
		if err := s.writeAppSecret(ctx, appSecretName(result.ID), appSecrets{result.PrivateKey, result.ClientSecret}); err != nil {
			return err
		}
		wroteSecret = true
		return nil
	})
	if err != nil {
		if wroteSecret {
			s.forgetUnstoredApp(ctx, result.ID, loginKey, err)
		}
		return "", err
	}
	return s.web.base + "/apps/" + slug + "/installations/new?" + url.Values{"state": {nextState}}.Encode(), nil
}

func (s *Service) forgetUnstoredApp(ctx context.Context, appID int64, loginKey string, cause error) {
	var failed *store.Error
	if errors.As(cause, &failed) && failed.Outcome() == store.OutcomeUnknown {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
	defer cancel()
	_ = s.store.Write(cleanup, func(ctx context.Context, tx *store.Tx) error {
		if err := lockLogin(ctx, tx, loginKey); err != nil {
			return err
		}
		var stored bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM github_apps WHERE app_id = $1)`, appID).Scan(&stored); err != nil || stored {
			return err
		}
		return s.secrets.DeleteSecret(ctx, appSecretName(appID))
	})
}

// AuthorizeGitHubApp starts a fresh authorization for an installed App.
func (s *Service) AuthorizeGitHubApp(ctx context.Context, req *connect.Request[webv1.AuthorizeGitHubAppRequest]) (*connect.Response[webv1.AuthorizeGitHubAppResponse], error) {
	login := req.Msg.GetLogin()
	if !loginPattern.MatchString(login) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidLogin)
	}
	var address string
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		app, err := scanApp(tx.QueryRow(ctx, appSelect+` WHERE g.login_key = $1 AND g.installation_id IS NOT NULL FOR SHARE OF g`,
			strings.ToLower(login)))
		if isNoRows(err) {
			return errNoAccount
		}
		if err != nil {
			return err
		}
		public, err := settings.PublicAddress(ctx, tx, s.publicAddress)
		if err != nil {
			return err
		}
		if public == "" {
			return store.NewDomainError("Set the service's public address before authorizing a GitHub App.")
		}
		state, err := s.newState(ctx, tx, "", &app.id)
		if err != nil {
			return err
		}
		query := url.Values{"client_id": {app.clientID}, "state": {state}, "redirect_uri": {strings.TrimRight(public, "/") + authorizedPath}}
		address = s.web.base + "/login/oauth/authorize?" + query.Encode()
		return nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&webv1.AuthorizeGitHubAppResponse{Address: address}), nil
}

type installation struct {
	ID        int64      `json:"id"`
	AppID     int64      `json:"app_id"`
	Account   gitHubUser `json:"account"`
	Selection string     `json:"repository_selection"`
}

func (i installation) matches(app gitHubApp) bool {
	return i.ID > 0 && i.AppID == app.id && strings.EqualFold(i.Account.Login, app.login) &&
		(app.installationID == 0 || i.ID == app.installationID) &&
		(i.Selection == "all" || i.Selection == "selected")
}

func (s *Service) installationCount(ctx context.Context, app gitHubApp, i installation) (uint32, error) {
	if i.Selection == "all" {
		return 0, nil
	}
	keys, err := s.readAppSecrets(ctx, app.id)
	if err != nil {
		return 0, err
	}
	credential, err := s.mintInstallationToken(ctx, app, keys, i.ID, "")
	if err != nil {
		return 0, err
	}
	_, count, err := s.installationRepositories(ctx, credential.token, "/installation/repositories", 1, 1)
	return count, err
}

func (s *Service) saveInstallation(ctx context.Context, tx *store.Tx, app gitHubApp, i installation, count uint32) error {
	if _, err := tx.Exec(ctx, `
UPDATE github_apps SET installation_id = $2, all_repositories = $3, repository_count = $4
WHERE app_id = $1`, app.id, i.ID, i.Selection == "all", count); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE github_accounts SET refused = false, user_id = coalesce(NULLIF($2::bigint, 0), user_id),
    connected_at = CASE WHEN $3 THEN $4 ELSE connected_at END
WHERE login_key = $1 AND via = 'app'`, app.loginKey, i.Account.ID, app.installationID == 0, s.now()); err != nil {
		return err
	}
	s.forgetInstallation(i.ID)
	return settings.ReconcileGitHubMode(ctx, tx)
}

func (s *Service) installationRepositories(ctx context.Context, token, path string, page, perPage int) ([]gitHubRepo, uint32, error) {
	var result struct {
		Count        uint32       `json:"total_count"`
		Repositories []gitHubRepo `json:"repositories"`
	}
	query := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}
	err := s.github.get(ctx, token, path, query, maxReposBytes, &result)
	if len(result.Repositories) > perPage {
		return nil, 0, errGitHubReply
	}
	return result.Repositories, result.Count, err
}

func (s *Service) appRepositoryPage(ctx context.Context, account account, page int) ([]gitHubRepo, bool, error) {
	app := gitHubApp{id: account.appID, installationID: account.installationID, login: account.login}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		app, err = scanApp(tx.QueryRow(ctx, appSelect+" WHERE g.app_id = $1", app.id))
		return err
	})
	if err != nil {
		return nil, false, err
	}
	keys, err := s.readAppSecrets(ctx, app.id)
	if err != nil {
		return nil, false, err
	}
	credential, err := s.mintInstallationToken(ctx, app, keys, app.installationID, "")
	if err != nil {
		if hasGitHubStatus(err, http.StatusUnauthorized, http.StatusNotFound) {
			if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				return markAppRefused(ctx, tx, app)
			}); err != nil {
				return nil, false, err
			}
			return nil, false, errRefused
		}
		return nil, false, err
	}
	repos, count, err := s.installationRepositories(ctx, credential.token, "/installation/repositories", page, reposPerPage)
	return repos, uint64(page)*reposPerPage < uint64(count), err
}

func markAppRefused(ctx context.Context, tx *store.Tx, app gitHubApp) error {
	_, err := tx.Exec(ctx, `
UPDATE github_accounts a SET refused = true
FROM github_apps g WHERE a.login_key = g.login_key AND a.via = 'app' AND g.app_id = $1`, app.id)
	return err
}

func validCallbackCode(code string) bool {
	return len(code) <= 512 && validToken(code) && !strings.ContainsAny(code, "/\\%?#")
}

func validGitHubExpiry(at, now time.Time) bool {
	return at.After(now) && at.Before(now.AddDate(1, 0, 0))
}
