package connections

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AppCallback handles the three routes after the web router verifies the owner's session.
func (s *Service) AppCallback(w http.ResponseWriter, r *http.Request) {
	var redirect string
	var err error
	query := r.URL.Query()
	switch r.URL.Path {
	case createdPath:
		redirect, err = s.created(r.Context(), query.Get("state"), query.Get("code"))
	case installedPath:
		err = s.installed(r.Context(), query)
	case authorizedPath:
		err = s.authorized(r.Context(), query)
	default:
		http.NotFound(w, r)
		return
	}
	if redirect == "" {
		// The interface reads its route from the fragment. The server has no page of its own.
		redirect = "/#/settings?section=connections"
	}
	if err != nil {
		message := "GitHub could not finish connecting the App."
		switch {
		case errors.Is(err, errStateMismatch):
			message = errStateMismatch.Error()
		case errors.Is(err, errStateExpired):
			message = errStateExpired.Error()
		case errors.Is(err, errAppExists):
			message = errAppExists.Error()
		}
		redirect += "&" + url.Values{"github_app_error": {message}}.Encode()
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

func (s *Service) installed(ctx context.Context, query url.Values) error {
	installationID, err := strconv.ParseInt(query.Get("installation_id"), 10, 64)
	if err != nil || installationID <= 0 {
		return errStateMismatch
	}
	var where string
	id := installationID
	switch query.Get("setup_action") {
	case "install":
		if query.Get("code") != "" {
			return s.authorized(ctx, query)
		}
		state, err := s.takeState(ctx, query.Get("state"), true)
		if err != nil {
			return err
		}
		where, id = "g.app_id = $1", *state.appID
	case "update":
		where = "g.installation_id = $1"
	default:
		return errStateMismatch
	}

	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return err
		}
		app, err := scanApp(tx.QueryRow(ctx, appSelect+" WHERE "+where+" FOR UPDATE OF a, g", id))
		if isNoRows(err) {
			return errStateMismatch
		}
		if err != nil {
			return err
		}
		// GitHub's setup URL can be called by anyone. Only an installation read back
		// with this private App's credential can change it.
		keys, err := s.readAppSecrets(ctx, app.id)
		if err != nil {
			return err
		}
		jwt, err := s.signApp(keys, app.clientID)
		if err != nil {
			return err
		}
		var i installation
		path := "/app/installations/" + strconv.FormatInt(installationID, 10)
		if err := s.github.get(ctx, jwt, path, nil, maxUserBytes, &i); err != nil {
			return err
		}
		if i.ID != installationID || !i.matches(app) {
			return errStateMismatch
		}
		count, err := s.installationCount(ctx, app, i)
		if err != nil {
			return err
		}
		return s.saveInstallation(ctx, tx, app, i, count)
	})
}

func (s *Service) authorized(ctx context.Context, query url.Values) error {
	code := query.Get("code")
	if !validCallbackCode(code) {
		return errStateMismatch
	}
	state, err := s.takeState(ctx, query.Get("state"), true)
	if err != nil {
		return err
	}
	var requestedID int64
	if raw := query.Get("installation_id"); raw != "" {
		requestedID, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || requestedID <= 0 {
			return errStateMismatch
		}
	}
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return err
		}
		app, err := scanApp(tx.QueryRow(ctx, appSelect+" WHERE g.app_id = $1 FOR UPDATE OF a, g", *state.appID))
		if isNoRows(err) {
			return errStateMismatch
		}
		if err != nil {
			return err
		}
		keys, err := s.readAppSecrets(ctx, app.id)
		if err != nil {
			return err
		}
		tokens, err := s.exchangeOwnerToken(ctx, app.clientID, keys.ClientSecret, url.Values{"code": {code}})
		if err != nil {
			return err
		}
		user, err := s.github.user(ctx, tokens.Token, "/user")
		if err != nil {
			return err
		}
		i, err := s.authorizedInstallation(ctx, tokens.Token, app, requestedID)
		if err != nil {
			return err
		}
		count, err := s.installationCount(ctx, app, i)
		if err != nil {
			return err
		}
		if err := s.saveInstallation(ctx, tx, app, i, count); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE github_apps SET owner_authorized = true, owner_login = $2, owner_user_id = $3 WHERE app_id = $1`,
			app.id, user.Login, user.ID); err != nil {
			return err
		}
		return s.writeAppSecret(ctx, ownerSecretName(app.id), tokens)
	})
}

func (s *Service) authorizedInstallation(ctx context.Context, token string, app gitHubApp, id int64) (installation, error) {
	for page := 1; page <= maxGitHubPage; page++ {
		query := url.Values{"per_page": {strconv.Itoa(reposPerPage)}, "page": {strconv.Itoa(page)}}
		var result struct {
			Installations []installation `json:"installations"`
		}
		err := s.github.get(ctx, token, "/user/installations", query, maxReposBytes, &result)
		if err != nil {
			return installation{}, err
		}
		for _, i := range result.Installations {
			if (id == 0 || id == i.ID) && i.matches(app) {
				return i, nil
			}
		}
		if len(result.Installations) < reposPerPage {
			break
		}
	}
	return installation{}, errStateMismatch
}
