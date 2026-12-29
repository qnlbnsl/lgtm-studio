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
	"unicode"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of the sign-in's lists on GitHub.
const (
	// maxInstallationPages bounds the pages of GET /user/installations.
	maxInstallationPages = 10
	// maxCoveredRepositoryPages bounds the pages of repositories that the server reads for one
	// installation with selected repositories, so at most 1,000 names are kept.
	maxCoveredRepositoryPages = 10
	// refreshEvery is the least time between two lists of the installations that a miss of
	// GetPushToken starts.
	refreshEvery = time.Minute
	// listAgain is the least time between two lists of the installations that ListGitHubAccounts
	// starts, so that a website that polls after "Install on GitHub" does not flood GitHub.
	listAgain = 5 * time.Second
	// tokenLimit is the longest validity that GetPushToken reports for a token of the sign-in.
	tokenLimit = time.Hour
	// noReplyDomain is GitHub's domain of no-reply addresses.
	noReplyDomain = "users.noreply.github.com"
)

// errSignInEnded says that GitHub no longer accepts the sign-in's tokens.
var errSignInEnded = errors.New("GitHub ended the sign-in. Sign in to GitHub again.")

// signInSecretName names the OpenBao entry of the sign-in's tokens.
func signInSecretName(loginKey string) string { return "github/sign-in/" + loginKey }

// signInUser is the part of GET /user that a sign-in reads.
type signInUser struct {
	Login string  `json:"login"`
	ID    int64   `json:"id"`
	Name  *string `json:"name"`
}

// finishSignIn reads the person's account and address with the new token, stores the sign-in and
// its tokens, and asks every machine online for its signing key. A sign-in of another account
// replaces the earlier one, because the server holds at most one.
func (s *Service) finishSignIn(ctx context.Context, tokens ownerTokens) (string, error) {
	var user signInUser
	if err := s.github.get(ctx, tokens.Token, "/user", nil, maxUserBytes, &user); err != nil {
		return "", err
	}
	if user.ID <= 0 || !loginPattern.MatchString(user.Login) {
		return "", errGitHubReply
	}
	name := user.Login
	if user.Name != nil && validAuthorName(*user.Name) {
		name = *user.Name
	}
	email := s.signInEmail(ctx, tokens.Token, user)
	loginKey := strings.ToLower(user.Login)
	var replaced []string
	wrote := false
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		replaced, wrote = replaced[:0], false
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return err
		}
		if err := lockLogin(ctx, tx, loginKey); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
DELETE FROM github_accounts WHERE via = 'sign_in' AND login_key <> $1 RETURNING login_key`, loginKey)
		if err != nil {
			return err
		}
		for rows.Next() {
			var old string
			if err := rows.Scan(&old); err != nil {
				rows.Close()
				return err
			}
			replaced = append(replaced, old)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO github_accounts (login_key, login, via, kind, user_id, connected_at, refused)
VALUES ($1, $2, 'sign_in', 'personal', $3, $4, false)
ON CONFLICT (login_key, via) DO UPDATE SET
    login = EXCLUDED.login, user_id = EXCLUDED.user_id, connected_at = EXCLUDED.connected_at, refused = false`,
			loginKey, user.Login, user.ID, s.now()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO github_sign_ins (login_key, author_name, author_email) VALUES ($1, $2, $3)
ON CONFLICT (login_key) DO UPDATE SET author_name = EXCLUDED.author_name, author_email = EXCLUDED.author_email`,
			loginKey, name, email); err != nil {
			return err
		}
		if err := s.writeAppSecret(ctx, signInSecretName(loginKey), tokens); err != nil {
			return err
		}
		wrote = true
		return nil
	})
	if err != nil {
		if wrote {
			s.forgetUnstoredSignIn(ctx, loginKey, err)
		}
		return "", err
	}
	for _, old := range replaced {
		_ = s.secrets.DeleteSecret(ctx, signInSecretName(old))
	}
	// The installations and the signing keys follow. Neither decides whether the sign-in worked.
	if err := s.refreshSignIn(ctx); err != nil {
		s.log("The installations of the GitHub sign-in could not be listed.")
	}
	if err := s.AskSigningKeys(ctx); err != nil {
		s.log("The machines could not be asked for their signing keys.")
	}
	return user.Login, nil
}

// forgetUnstoredSignIn deletes the tokens of a sign-in whose row did not commit.
func (s *Service) forgetUnstoredSignIn(ctx context.Context, loginKey string, cause error) {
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
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_sign_ins WHERE login_key = $1)`, loginKey).Scan(&stored); err != nil || stored {
			return err
		}
		return s.secrets.DeleteSecret(ctx, signInSecretName(loginKey))
	})
}

// validAuthorName accepts a name that Git can record: 1 to 256 bytes of text without control
// characters or the angle brackets that delimit the address.
func validAuthorName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 256 && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || r == '<' || r == '>' })
}

// validAuthorEmail accepts an address of 3 to 254 bytes with one at sign and no space, control
// character or angle bracket.
func validAuthorEmail(email string) bool {
	return len(email) >= 3 && len(email) <= 254 && strings.Count(email, "@") == 1 && utf8.ValidString(email) &&
		!strings.ContainsFunc(email, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '<' || r == '>' })
}

// signInEmail returns the person's primary verified address from GET /user/emails, or GitHub's
// no-reply address of the account when there is none or the App may not read the addresses.
func (s *Service) signInEmail(ctx context.Context, token string, user signInUser) string {
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := s.github.get(ctx, token, "/user/emails", url.Values{"per_page": {"100"}}, maxUserBytes, &emails); err == nil {
		for _, email := range emails {
			if email.Primary && email.Verified && validAuthorEmail(email.Email) {
				return email.Email
			}
		}
	}
	return noReplyAddress(user.ID, user.Login)
}

func noReplyAddress(id int64, login string) string {
	return strconv.FormatInt(id, 10) + "+" + login + "@" + noReplyDomain
}

// signIn is the stored sign-in.
type signIn struct {
	loginKey, login, name, email string
	connectedAt                  time.Time
	refused                      bool
	refreshedAt                  *time.Time
}

// readSignIn returns the stored sign-in, and false when there is none.
func readSignIn(ctx context.Context, q settings.Querier) (signIn, bool, error) {
	var in signIn
	err := q.QueryRow(ctx, `
SELECT a.login_key, a.login, s.author_name, s.author_email, a.connected_at, a.refused, s.installations_refreshed_at
FROM github_sign_ins s JOIN github_accounts a ON a.login_key = s.login_key AND a.via = 'sign_in'
ORDER BY a.connected_at DESC LIMIT 1`).Scan(&in.loginKey, &in.login, &in.name, &in.email, &in.connectedAt, &in.refused, &in.refreshedAt)
	if isNoRows(err) {
		return signIn{}, false, nil
	}
	return in, err == nil, err
}

// signInToken returns a token of the sign-in that is valid for at least ten more minutes, and
// renews it with the refresh token, which needs no client secret for the device flow. A renewal
// that GitHub refuses ends the sign-in.
func (s *Service) signInToken(ctx context.Context, loginKey string) (ownerTokens, error) {
	s.signIns.tokenMu.Lock()
	defer s.signIns.tokenMu.Unlock()
	raw, found, err := s.secrets.ReadSecret(ctx, signInSecretName(loginKey))
	defer clear(raw)
	if err != nil {
		return ownerTokens{}, errVault
	}
	var tokens ownerTokens
	if !found || json.Unmarshal(raw, &tokens) != nil || !validToken(tokens.Token) {
		return ownerTokens{}, errSignInEnded
	}
	now := s.now()
	if tokens.ExpiresAt.IsZero() || tokens.ExpiresAt.After(now.Add(renewWithin)) {
		return tokens, nil
	}
	if !validToken(tokens.RefreshToken) || !tokens.RefreshExpiresAt.After(now) {
		return ownerTokens{}, errSignInEnded
	}
	var reply deviceTokenReply
	form := url.Values{"client_id": {s.signInClientID}, "grant_type": {"refresh_token"}, "refresh_token": {tokens.RefreshToken}}
	err = s.web.do(ctx, http.MethodPost, "", "/login/oauth/access_token", "application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()), maxUserBytes, &reply)
	if hasGitHubStatus(err, http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound, http.StatusUnprocessableEntity) {
		return ownerTokens{}, errSignInEnded
	}
	if err != nil {
		return ownerTokens{}, err
	}
	switch reply.Error {
	case "":
	case "bad_refresh_token", "invalid_grant", "expired_token", "access_denied", "unauthorized_client":
		return ownerTokens{}, errSignInEnded
	default:
		return ownerTokens{}, errGitHub
	}
	renewed, ok := s.readTokenReply(reply)
	if !ok {
		return ownerTokens{}, errGitHubReply
	}
	// GitHub consumed the old refresh token, so the new tokens are written even when the caller
	// stopped waiting.
	write, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
	defer cancel()
	if err := s.writeAppSecret(write, signInSecretName(loginKey), renewed); err != nil {
		return ownerTokens{}, err
	}
	s.log("The token of the GitHub sign-in was renewed.")
	return renewed, nil
}

// markSignInRefused records that GitHub refused the sign-in's tokens.
func markSignInRefused(ctx context.Context, tx *store.Tx, loginKey string) error {
	_, err := tx.Exec(ctx, `UPDATE github_accounts SET refused = true WHERE login_key = $1 AND via = 'sign_in'`, loginKey)
	return err
}

// signInInstallation is one installation of the App that the sign-in reaches.
type signInInstallation struct {
	id           int64
	login, kind  string
	all          bool
	count        uint32
	repositories []string
}

// listSignInInstallations reads the installations that the person's token reaches, and the names of
// the repositories of each installation with selected repositories.
func (s *Service) listSignInInstallations(ctx context.Context, token string) ([]signInInstallation, error) {
	var found []signInInstallation
	for page := 1; page <= maxInstallationPages; page++ {
		var reply struct {
			Count         int            `json:"total_count"`
			Installations []installation `json:"installations"`
		}
		query := url.Values{"per_page": {strconv.Itoa(reposPerPage)}, "page": {strconv.Itoa(page)}}
		if err := s.github.get(ctx, token, "/user/installations", query, maxReposBytes, &reply); err != nil {
			return nil, err
		}
		if len(reply.Installations) > reposPerPage {
			return nil, errGitHubReply
		}
		for _, i := range reply.Installations {
			if i.ID <= 0 || !loginPattern.MatchString(i.Account.Login) || (i.Selection != "all" && i.Selection != "selected") {
				continue
			}
			kind := "personal"
			if i.Account.Type == "Organization" {
				kind = "organization"
			}
			entry := signInInstallation{id: i.ID, login: i.Account.Login, kind: kind, all: i.Selection == "all"}
			path := "/user/installations/" + strconv.FormatInt(i.ID, 10) + "/repositories"
			for repoPage := 1; repoPage <= maxCoveredRepositoryPages; repoPage++ {
				perPage := reposPerPage
				if entry.all {
					// An installation of every repository needs only its count.
					perPage = 1
				}
				repos, count, err := s.installationRepositories(ctx, token, path, repoPage, perPage)
				if err != nil {
					return nil, err
				}
				entry.count = count
				if entry.all {
					break
				}
				for _, repo := range repos {
					if repo.usable() {
						entry.repositories = append(entry.repositories, strings.ToLower(repo.FullName))
					}
				}
				if len(repos) < perPage || uint64(repoPage)*uint64(perPage) >= uint64(count) {
					break
				}
			}
			found = append(found, entry)
		}
		if len(reply.Installations) < reposPerPage {
			break
		}
	}
	return found, nil
}

// saveSignInInstallations replaces the stored installations of the sign-in.
func (s *Service) saveSignInInstallations(ctx context.Context, tx *store.Tx, loginKey string, installations []signInInstallation) error {
	if _, err := tx.Exec(ctx, `DELETE FROM github_sign_in_installations WHERE login_key = $1`, loginKey); err != nil {
		return err
	}
	for _, i := range installations {
		repositories := i.repositories
		if repositories == nil {
			repositories = []string{}
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO github_sign_in_installations
    (installation_id, login_key, account_login, account_key, kind, all_repositories, repository_count, repositories)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (installation_id) DO NOTHING`,
			i.id, loginKey, i.login, strings.ToLower(i.login), i.kind, i.all, int32(min(i.count, 1<<31-1)), repositories); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE github_sign_ins SET installations_refreshed_at = $2 WHERE login_key = $1`, loginKey, s.now())
	return err
}

// refreshSignIn lists the sign-in's installations on GitHub and stores them in a write of its own.
// A sign-in whose token GitHub refuses is marked. Without a sign-in it does nothing.
func (s *Service) refreshSignIn(ctx context.Context) error {
	var in signIn
	var found bool
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		in, found, err = readSignIn(ctx, tx)
		return err
	}); err != nil || !found {
		return err
	}
	installations, refused, err := s.fetchSignInInstallations(ctx, in.loginKey)
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		// An older network reply must not affect a newly connected account.
		current, exists, readErr := readSignIn(ctx, tx)
		if readErr != nil || !exists || current.loginKey != in.loginKey || !current.connectedAt.Equal(in.connectedAt) {
			return readErr
		}
		if refused {
			return markSignInRefused(ctx, tx, in.loginKey)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE github_accounts SET refused = false WHERE login_key = $1 AND via = 'sign_in'`, in.loginKey); err != nil {
			return err
		}
		return s.saveSignInInstallations(ctx, tx, in.loginKey, installations)
	})
}

// refreshSignInSoon lists the sign-in's installations again unless the last list is only seconds
// old. Without a sign-in, or with one that GitHub refused, it does nothing.
func (s *Service) refreshSignInSoon(ctx context.Context) error {
	var in signIn
	var found bool
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		in, found, err = readSignIn(ctx, tx)
		return err
	}); err != nil || !found || in.refused {
		return err
	}
	if in.refreshedAt != nil && s.now().Sub(*in.refreshedAt) < listAgain {
		return nil
	}
	return s.refreshSignIn(ctx)
}

// fetchSignInInstallations reads the installations with a fresh token. The second result says that
// GitHub refused the sign-in.
func (s *Service) fetchSignInInstallations(ctx context.Context, loginKey string) ([]signInInstallation, bool, error) {
	tokens, err := s.signInToken(ctx, loginKey)
	if errors.Is(err, errSignInEnded) {
		return nil, true, err
	}
	if err != nil {
		return nil, false, err
	}
	installations, err := s.listSignInInstallations(ctx, tokens.Token)
	if hasGitHubStatus(err, http.StatusUnauthorized) {
		return nil, true, err
	}
	return installations, false, err
}

// signInCover is the sign-in that covers a repository.
type signInCover struct {
	loginKey string
	identity *linkv1.GitIdentity
	// public is the identity with the login instead of the person's name.
	public *linkv1.GitIdentity
}

// coveringSignIn reads, without asking GitHub, whether an installation of the stored sign-in that
// GitHub has not refused reaches the repository, named "owner/name".
func coveringSignIn(ctx context.Context, q settings.Querier, repository string) (signInCover, bool, error) {
	owner, _, ok := strings.Cut(repository, "/")
	if !ok {
		return signInCover{}, false, nil
	}
	var cover signInCover
	var name, login string
	var id int64
	err := q.QueryRow(ctx, `
SELECT s.login_key, s.author_name, a.login, coalesce(a.user_id, 0)
FROM github_sign_ins s
JOIN github_accounts a ON a.login_key = s.login_key AND a.via = 'sign_in' AND NOT a.refused
JOIN github_sign_in_installations i ON i.login_key = s.login_key
WHERE i.account_key = lower($1) AND (i.all_repositories OR lower($2) = ANY (i.repositories))
ORDER BY i.installation_id LIMIT 1`, owner, repository).Scan(&cover.loginKey, &name, &login, &id)
	if isNoRows(err) {
		return signInCover{}, false, nil
	}
	if err != nil {
		return signInCover{}, false, err
	}
	// A commit can become public, so it never carries the person's own address.
	cover.identity = &linkv1.GitIdentity{Name: name, Email: noReplyAddress(id, login), Sign: true}
	cover.public = &linkv1.GitIdentity{Name: login, Email: noReplyAddress(id, login), Sign: true}
	return cover, true, nil
}

// SignInIdentity replaces the identity of a Git choice with the person's GitHub name and
// GitHub's no-reply address, and turns signing on, when the person's sign-in covers the choice's repository. It asks
// GitHub nothing, so a start of an agent can call it in its write.
func SignInIdentity(ctx context.Context, q settings.Querier, choice settings.GitChoice) (settings.GitChoice, error) {
	cover, ok, err := mountedSignIn(ctx, q, choice.Repository)
	if ok {
		choice.Identity = cover.identity
	}
	return choice, err
}

// mountedSignIn is coveringSignIn for a caller whose database may lack the tables of the sign-in.
func mountedSignIn(ctx context.Context, q settings.Querier, repository string) (signInCover, bool, error) {
	if repository == "" {
		return signInCover{}, false, nil
	}
	var mounted bool
	if err := q.QueryRow(ctx, "SELECT to_regclass('github_sign_ins') IS NOT NULL").Scan(&mounted); err != nil || !mounted {
		return signInCover{}, false, err
	}
	return coveringSignIn(ctx, q, repository)
}

// GitChoice is settings.Git with the person's sign-in, which answers first for a repository that it
// covers. Whoever asks for the account of a repository uses it, because settings.Git knows only the
// accounts of a token and of an App.
func GitChoice(ctx context.Context, q settings.Querier, projectID string, remotes ...string) (settings.GitChoice, error) {
	choice, err := settings.Git(ctx, q, projectID, remotes...)
	if err != nil {
		return choice, err
	}
	return SignInIdentity(ctx, q, choice)
}

// PublicIdentity is the identity of GitChoice with GitHub's no-reply address, or nil when no account
// is connected for the repository.
func PublicIdentity(ctx context.Context, q settings.Querier, projectID, remote string) (*linkv1.GitIdentity, error) {
	choice, err := settings.Git(ctx, q, projectID, remote)
	if err != nil {
		return nil, err
	}
	cover, ok, err := mountedSignIn(ctx, q, choice.Repository)
	if ok {
		return cover.public, err
	}
	return choice.Identity, err
}

// MissingAccount says why no account is connected for a repository, named "owner/name".
func MissingAccount(ctx context.Context, q settings.Querier, repository string) (string, error) {
	in, found, err := readSignIn(ctx, q)
	switch {
	case err != nil:
		return "", err
	case found && in.refused:
		return errSignInEnded.Error(), nil
	case found:
		return "The GitHub App of the sign-in is not installed for " + repository + ".", nil
	}
	return "No GitHub account is connected for " + repository + ".", nil
}

// signInCredential returns a token of the sign-in for the repository, named "owner/name", when the
// sign-in covers it. A repository that the stored installations do not reach lists the
// installations again, at most once a minute, because the person may have just installed the App.
// It runs in the caller's write, as the other credentials do.
func (s *Service) signInCredential(ctx context.Context, tx *store.Tx, repository string) (*linkv1.GetPushTokenResponse, bool, error) {
	cover, ok, err := coveringSignIn(ctx, tx, repository)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		in, found, err := readSignIn(ctx, tx)
		if err != nil || !found || in.refused || (in.refreshedAt != nil && s.now().Sub(*in.refreshedAt) < refreshEvery) {
			return nil, false, err
		}
		installations, refused, err := s.fetchSignInInstallations(ctx, in.loginKey)
		switch {
		case refused:
			return nil, false, markSignInRefused(ctx, tx, in.loginKey)
		case err != nil:
			// GitHub could not list the installations, so the other credentials answer.
			return nil, false, nil
		}
		if err := s.saveSignInInstallations(ctx, tx, in.loginKey, installations); err != nil {
			return nil, false, err
		}
		if cover, ok, err = coveringSignIn(ctx, tx, repository); err != nil || !ok {
			return nil, false, err
		}
	}
	tokens, err := s.signInToken(ctx, cover.loginKey)
	if errors.Is(err, errSignInEnded) {
		s.log("GitHub ended the sign-in.")
		return nil, false, markSignInRefused(ctx, tx, cover.loginKey)
	}
	if err != nil {
		return nil, false, err
	}
	expiry := s.now().Add(tokenLimit)
	if !tokens.ExpiresAt.IsZero() && tokens.ExpiresAt.Before(expiry) {
		expiry = tokens.ExpiresAt
	}
	return &linkv1.GetPushTokenResponse{
		PushPath: linkv1.PushPath_PUSH_PATH_GIT, Repository: repository, Identity: cover.identity,
		ApiBase: s.github.base, Token: tokens.Token, ExpiresAt: timestamppb.New(expiry),
	}, true, nil
}

// HandOutCloneCredential answers GetPushToken for a clone that names its operation. A link on
// GitHub that the person's sign-in covers gets a token of the sign-in, and any other link uses the
// machine's own credentials.
func (s *Service) HandOutCloneCredential(ctx context.Context, tx *store.Tx, cloneLink string) (*linkv1.GetPushTokenResponse, error) {
	owner, repository := settings.GitHubRepository(cloneLink)
	if owner != "" {
		reply, ok, err := s.signInCredential(ctx, tx, owner+"/"+repository)
		if err != nil {
			return nil, s.credentialError(err)
		}
		if ok {
			return reply, nil
		}
	}
	return &linkv1.GetPushTokenResponse{MachineCredentials: true, PushPath: linkv1.PushPath_PUSH_PATH_GIT}, nil
}

// credentialError maps a failure of a credential to the reply of GetPushToken.
func (s *Service) credentialError(err error) error {
	if rate := s.rateLimitError(err); rate != nil {
		return rate
	}
	return publicError(err)
}

// readSignInAccounts returns the sign-in as accounts: one for each installation of the App that the
// person reaches, or the person's own account while the App has no installation. A non-empty
// onlyKey keeps the account of that login.
func readSignInAccounts(ctx context.Context, tx *store.ReadTx, onlyKey string) ([]account, error) {
	in, found, err := readSignIn(ctx, tx)
	if err != nil || !found {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
SELECT installation_id, account_login, account_key, kind, all_repositories, repository_count
FROM github_sign_in_installations WHERE login_key = $1 ORDER BY account_key, installation_id`, in.loginKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var accounts []account
	for rows.Next() {
		a := account{connectedAt: in.connectedAt, refused: in.refused, via: "sign_in", signInKey: in.loginKey}
		var count int32
		if err := rows.Scan(&a.installationID, &a.login, &a.key, &a.kind, &a.allRepositories, &count); err != nil {
			return nil, err
		}
		a.repositoryCount = uint32(max(count, 0))
		accounts = append(accounts, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		accounts = []account{{key: in.loginKey, login: in.login, connectedAt: in.connectedAt, refused: in.refused,
			via: "sign_in", kind: "personal", signInKey: in.loginKey}}
	}
	if onlyKey == "" {
		return accounts, nil
	}
	for _, a := range accounts {
		if a.key == onlyKey {
			return []account{a}, nil
		}
	}
	return nil, nil
}

// disconnectSignIn signs the person out: it deletes the machines' signing keys on GitHub while the
// token still works, then the sign-in's tokens and its rows. A key that GitHub does not delete is
// logged and does not stop the sign-out. The login names the person or an account of one of the
// sign-in's installations.
func (s *Service) disconnectSignIn(ctx context.Context, key, loginKey string) error {
	// The registration worker waits, so that it posts no key between the deletions and the sign-out.
	s.signing.mu.Lock()
	defer s.signing.mu.Unlock()
	var found string
	if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, signInOfLogin, loginKey).Scan(&found)
	}); err == nil {
		s.deleteSignInKeys(ctx, found)
	}
	write := receipt(key, lgtmv1connect.ConnectionServiceDisconnectGitHubProcedure, loginKey+":sign_in")
	_, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		var found string
		err := tx.QueryRow(ctx, signInOfLogin, loginKey).Scan(&found)
		if isNoRows(err) {
			return nil, errNoAccount
		}
		if err != nil {
			return nil, err
		}
		if err := lockLogin(ctx, tx, found); err != nil {
			return nil, err
		}
		if err := s.secrets.DeleteSecret(ctx, signInSecretName(found)); err != nil {
			return nil, errVault
		}
		if _, err := tx.Exec(ctx, `DELETE FROM github_accounts WHERE login_key = $1 AND via = 'sign_in'`, found); err != nil {
			return nil, err
		}
		// A saved sign-in mode falls back to a kind that is still connected. Issue 2095.
		if err := settings.ReconcileGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		return []byte{}, nil
	})
	if err == nil {
		s.log("The GitHub sign-in was removed.")
	}
	return err
}

// signInOfLogin finds the sign-in of a login that names the person or an account of one of the
// sign-in's installations.
const signInOfLogin = `
SELECT s.login_key FROM github_sign_ins s
WHERE s.login_key = $1 OR EXISTS (
    SELECT FROM github_sign_in_installations i WHERE i.login_key = s.login_key AND i.account_key = $1)
LIMIT 1`

// signInAccountMessage describes an account of the sign-in for the website.
func (s *Service) signInAccountMessage(a account, message *lgtmv1.GitHubAccount) {
	message.ConnectedBy = lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN
	message.AppLink = s.web.base + "/apps/" + s.signInSlug
	message.OwnerAuthorized = true
	if a.installationID != 0 {
		path := "/settings/installations/"
		if a.kind == "organization" {
			path = "/organizations/" + a.login + path
		}
		message.InstallationLink = s.web.base + path + strconv.FormatInt(a.installationID, 10)
		message.AllRepositories = a.allRepositories
		message.RepositoryCount = a.repositoryCount
	}
}

// signInRepositoryPage reads one page of the repositories of an installation of the sign-in with
// the person's token.
func (s *Service) signInRepositoryPage(ctx context.Context, a account, page int) ([]gitHubRepo, bool, error) {
	if a.installationID == 0 {
		// The App has no installation that the person reaches, so there is nothing to list.
		return nil, false, nil
	}
	tokens, err := s.signInToken(ctx, a.signInKey)
	if err == nil {
		path := "/user/installations/" + strconv.FormatInt(a.installationID, 10) + "/repositories"
		var repos []gitHubRepo
		var count uint32
		repos, count, err = s.installationRepositories(ctx, tokens.Token, path, page, reposPerPage)
		if err == nil {
			return repos, uint64(page)*reposPerPage < uint64(count), nil
		}
	}
	if errors.Is(err, errSignInEnded) || hasGitHubStatus(err, http.StatusUnauthorized) {
		if markErr := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			return markSignInRefused(ctx, tx, a.signInKey)
		}); markErr != nil {
			return nil, false, markErr
		}
		return nil, false, errRefused
	}
	if hasGitHubStatus(err, http.StatusNotFound, http.StatusForbidden) {
		// The person removed the installation since the last list.
		return nil, false, nil
	}
	return nil, false, err
}
