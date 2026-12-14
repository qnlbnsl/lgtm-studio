// Package connections connects the owner's GitHub accounts and searches their repositories.
//
// The server keeps GitHub's credentials in OpenBao and serves a push credential only to the
// authenticated client that owns the checkout.
package connections

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Secrets keeps a value by name in OpenBao. A value is never logged or returned in a reply.
type Secrets interface {
	// WriteSecret stores value under name, and replaces an earlier value.
	WriteSecret(ctx context.Context, name string, value []byte) error
	// ReadSecret returns the value under name, and false when none is stored.
	ReadSecret(ctx context.Context, name string) ([]byte, bool, error)
	// DeleteSecret removes the value under name and every earlier version of it. A name without
	// a value is not an error.
	DeleteSecret(ctx context.Context, name string) error
}

// Options holds the settings of the Connections service that a test may change.
type Options struct {
	// APIBase is the base address of GitHub's API. Empty means https://api.github.com.
	APIBase string
	// WebBase is the base address for GitHub's browser and OAuth endpoints.
	WebBase string
	// PublicAddress is the callback origin when the service setting is empty.
	PublicAddress string
	// PageOrigin returns the plain HTTP origin of the website page that made a call. GitHub returns
	// the browser there, where the owner is signed in.
	PageOrigin func(context.Context) (string, bool)
	// Now controls credential and state expiry in tests.
	Now func() time.Time
	// NotifyPushFailure records a bell entry in the transaction that marks the account.
	NotifyPushFailure func(context.Context, *store.Tx, string) error
	// HTTP sends the requests to GitHub. Nil means a client of this package.
	HTTP *http.Client
	// SignInClientID and SignInSlug name the GitHub App of the device sign-in. Empty means the
	// shared LGTM Studio App, DefaultSignInClientID and DefaultSignInSlug.
	SignInClientID string
	SignInSlug     string
	// Life ends the polling of every device sign-in and the registration of signing keys when the
	// server stops. Nil means a context that never ends.
	Life context.Context
	// Session returns the digest of the website session of a call, so that only the session that
	// started a sign-in reads or cancels it. Nil binds every sign-in to no session.
	Session func(context.Context) ([32]byte, bool)
	// Logger records the steps of a sign-in. It never receives a token or a device code. Nil
	// logs nothing.
	Logger *slog.Logger
	// PollUnit is the length of one second of GitHub's polling interval and of a code's life.
	// Tests shorten it. Zero means a second.
	PollUnit time.Duration
}

// Limits of the requests.
const (
	maxTokenBytes = 8192
	maxQueryBytes = 256
	// enoughResults ends a search page once it holds this many repositories.
	enoughResults = 25
	// maxPagesPerSearch bounds the pages of GitHub that one search call reads.
	maxPagesPerSearch = 4
	// maxGitHubPage bounds the page number that a page token may carry.
	maxGitHubPage = 1000
	// forgetTimeout bounds the removal of a token whose account did not commit.
	forgetTimeout = 10 * time.Second
)

// The fixed sentences of the refusals. None of them repeats a value of the request.
var (
	errInvalidToken     = errors.New("The token is invalid.")
	errInvalidLogin     = errors.New("The login is invalid.")
	errInvalidQuery     = errors.New("The search text is invalid.")
	errInvalidPageToken = errors.New("The page token is invalid.")
	errNoAccount        = store.NewDomainError("The GitHub account is not connected.")
	errAccountRefused   = errors.New("GitHub refused the token of this account. Connect the account again.")
	errVault            = store.NewDomainError("The server could not reach OpenBao.")
	errInternal         = errors.New("The server could not complete the request.")
)

// Service implements the generated Connection service.
type Service struct {
	store             *store.Store
	secrets           Secrets
	github            *gitHubClient
	web               *gitHubClient
	publicAddress     string
	pageOrigin        func(context.Context) (string, bool)
	now               func() time.Time
	notifyPushFailure func(context.Context, *store.Tx, string) error
	cacheMu           sync.Mutex
	installationCache map[installationCacheKey]pushCredential
	// The device sign-in of the guided first run of 2026-12-07.
	signInClientID string
	signInSlug     string
	life           context.Context
	session        func(context.Context) ([32]byte, bool)
	logger         *slog.Logger
	pollUnit       time.Duration
	signIns        signIns
	signing        signingKeys
}

var _ lgtmv1connect.ConnectionServiceHandler = (*Service)(nil)

// NewService returns the Connection service. It refuses a base address of GitHub's API that is
// not HTTPS, except plain HTTP to a literal loopback address for a stand-in.
func NewService(s *store.Store, secrets Secrets, options Options) (*Service, error) {
	base, err := apiBase(options.APIBase)
	if err != nil {
		return nil, err
	}
	web := productionWeb
	if options.WebBase != "" {
		web, err = apiBase(options.WebBase)
		if err != nil {
			return nil, err
		}
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	clientID, slug := cmp.Or(options.SignInClientID, DefaultSignInClientID), cmp.Or(options.SignInSlug, DefaultSignInSlug)
	if !ValidSignInClientID(clientID) || !ValidSignInSlug(slug) {
		return nil, errors.New("The client identifier or the slug of the GitHub App is invalid.")
	}
	life := options.Life
	if life == nil {
		life = context.Background()
	}
	return &Service{
		store: s, secrets: secrets, github: newGitHubClient(base, options.HTTP), web: newGitHubClient(web, options.HTTP),
		publicAddress: strings.TrimRight(options.PublicAddress, "/"), pageOrigin: options.PageOrigin, now: now, notifyPushFailure: options.NotifyPushFailure,
		installationCache: make(map[installationCacheKey]pushCredential),
		signInClientID:    clientID, signInSlug: slug, life: life, session: options.Session, logger: options.Logger,
		pollUnit: cmp.Or(options.PollUnit, time.Second),
		signIns:  signIns{pending: map[string]*pendingSignIn{}},
		signing:  signingKeys{poke: make(chan struct{}, 1)},
	}, nil
}

// log records one step of a sign-in or of a signing key. The arguments never hold a secret.
func (s *Service) log(message string, args ...any) {
	if s.logger != nil {
		s.logger.Info(message, args...)
	}
}

// account is one row of github_accounts.
type account struct {
	key             string
	login           string
	connectedAt     time.Time
	refused         bool
	via             string
	kind            string
	appID           int64
	slug            string
	installationID  int64
	allRepositories bool
	repositoryCount uint32
	ownerAuthorized bool
	// signInKey is the login of the person whose sign-in reaches an account of via "sign_in".
	signInKey string
}

func (s *Service) accountMessage(a account) *lgtmv1.GitHubAccount {
	message := &lgtmv1.GitHubAccount{
		Login: a.login, ConnectedAt: timestamppb.New(a.connectedAt), Refused: a.refused,
		ConnectedBy: lgtmv1.GithubMode_GITHUB_MODE_TOKEN, Kind: lgtmv1.GithubAccountKind_GITHUB_ACCOUNT_KIND_PERSONAL,
	}
	if a.kind == "organization" {
		message.Kind = lgtmv1.GithubAccountKind_GITHUB_ACCOUNT_KIND_ORGANIZATION
	}
	if a.via == "app" {
		message.ConnectedBy = lgtmv1.GithubMode_GITHUB_MODE_APP
		message.BotName = a.slug + "[bot]"
		message.AppLink = s.web.base + "/apps/" + a.slug
		if a.installationID != 0 {
			path := "/settings/installations/"
			if a.kind == "organization" {
				path = "/organizations/" + a.login + path
			}
			message.InstallationLink = s.web.base + path + strconv.FormatInt(a.installationID, 10)
		}
		message.AllRepositories = a.allRepositories
		message.RepositoryCount = a.repositoryCount
		message.OwnerAuthorized = a.ownerAuthorized
	}
	if a.via == "sign_in" {
		s.signInAccountMessage(a, message)
	}
	return message
}

// secretName names the OpenBao entry of an account's token.
func secretName(loginKey string) string { return "github/" + loginKey }

// ListGitHubAccounts returns the connected accounts in the order of their logins.
// The installations of a sign-in are listed again on GitHub first, so that the website sees an
// installation that the person just made.
func (s *Service) ListGitHubAccounts(ctx context.Context, _ *connect.Request[lgtmv1.ListGitHubAccountsRequest]) (*connect.Response[lgtmv1.ListGitHubAccountsResponse], error) {
	if err := s.refreshSignInSoon(ctx); err != nil {
		s.log("The installations of the GitHub sign-in could not be listed.")
	}
	accounts, mode, err := s.accounts(ctx, "", false)
	if err != nil {
		return nil, publicError(err)
	}
	reply := &lgtmv1.ListGitHubAccountsResponse{ModeInUse: mode}
	for _, a := range accounts {
		reply.Accounts = append(reply.Accounts, s.accountMessage(a))
	}
	return connect.NewResponse(reply), nil
}

// ConnectGitHub checks a token with GitHub, keeps it in OpenBao, and stores its account.
// A token of an account that is already connected replaces the earlier token.
func (s *Service) ConnectGitHub(ctx context.Context, req *connect.Request[lgtmv1.ConnectGitHubRequest]) (*connect.Response[lgtmv1.ConnectGitHubResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	token := req.Msg.GetToken()
	if !validToken(token) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidToken)
	}
	user, err := s.github.user(ctx, token, "/user")
	if err != nil {
		return nil, publicError(err)
	}
	login := user.Login
	loginKey := strings.ToLower(login)
	// The fingerprint names the account and not the token, so no part of the token reaches the
	// receipt. A retry with the same key and a token of the same account returns the receipt and
	// writes nothing, and a key of another request writes nothing either. The token is written
	// only by the first call of a key, under the lock of the account's login and before the row
	// commits, so a stored account always had a token.
	write := receipt(key, lgtmv1connect.ConnectionServiceConnectGitHubProcedure, loginKey)
	wroteNew := false
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		if err := lockLogin(ctx, tx, loginKey); err != nil {
			return nil, err
		}
		if err := settings.ReconcileGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		var a account
		var inserted bool
		err := tx.QueryRow(ctx, `
INSERT INTO github_accounts (login_key, login, connected_at, refused, user_id)
VALUES ($1, $2, clock_timestamp(), false, NULLIF($3::bigint, 0))
ON CONFLICT (login_key, via) DO UPDATE SET
    login = EXCLUDED.login, connected_at = EXCLUDED.connected_at, refused = false,
    user_id = coalesce(EXCLUDED.user_id, github_accounts.user_id)
RETURNING login_key, login, connected_at, refused, xmax = 0`, loginKey, login, user.ID).Scan(&a.key, &a.login, &a.connectedAt, &a.refused, &inserted)
		if err != nil {
			return nil, err
		}
		if err := s.secrets.WriteSecret(ctx, secretName(loginKey), []byte(token)); err != nil {
			return nil, errVault
		}
		wroteNew = inserted
		if err := settings.ReconcileGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		return proto.Marshal(&lgtmv1.ConnectGitHubResponse{Account: s.accountMessage(a)})
	})
	if err != nil {
		if wroteNew {
			s.forgetUnstoredToken(ctx, loginKey, err)
		}
		return nil, publicError(err)
	}
	response := &lgtmv1.ConnectGitHubResponse{}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// lockLogin takes the lock of an account's login until the transaction ends. A connection holds
// it from before its insert until its row commits or rolls back, and the cleanup of a failed
// connection holds it while it reads the row and deletes the token. So the cleanup never deletes
// a token that a later connection wrote and has not committed yet.
func lockLogin(ctx context.Context, tx *store.Tx, loginKey string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-github-account:' || $1, 0))", loginKey)
	return err
}

// forgetUnstoredToken deletes the token of a new account whose row did not commit, so that no
// token stays in OpenBao without a connected account. When the database could not say whether the
// write committed, or another call stored the account since, the token stays. The read of the row
// and the deletion hold the login's lock.
func (s *Service) forgetUnstoredToken(ctx context.Context, loginKey string, cause error) {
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
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM github_accounts WHERE login_key = $1)`, loginKey).Scan(&stored); err != nil || stored {
			return err
		}
		return s.secrets.DeleteSecret(ctx, secretName(loginKey))
	})
}

// DisconnectGitHub deletes an account's token from OpenBao and removes the account.
func (s *Service) DisconnectGitHub(ctx context.Context, req *connect.Request[lgtmv1.DisconnectGitHubRequest]) (*connect.Response[lgtmv1.DisconnectGitHubResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	login := req.Msg.GetLogin()
	if !loginPattern.MatchString(login) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidLogin)
	}
	loginKey := strings.ToLower(login)
	via, ok := disconnectVia(req.Msg.GetConnectedBy())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidLogin)
	}
	if via == "sign_in" {
		if err := s.disconnectSignIn(ctx, key, loginKey); err != nil {
			return nil, publicError(err)
		}
		return connect.NewResponse(&lgtmv1.DisconnectGitHubResponse{}), nil
	}
	fingerprint := loginKey
	if via == "app" {
		fingerprint += ":app"
	}
	write := receipt(key, lgtmv1connect.ConnectionServiceDisconnectGitHubProcedure, fingerprint)
	var installationID int64
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := settings.LockGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		if err := lockLogin(ctx, tx, loginKey); err != nil {
			return nil, err
		}
		var found string
		err := tx.QueryRow(ctx, `SELECT login_key FROM github_accounts WHERE login_key = $1 AND via = $2 FOR UPDATE`,
			loginKey, via).Scan(&found)
		if isNoRows(err) {
			return nil, errNoAccount
		}
		if err != nil {
			return nil, err
		}
		names := []string{secretName(loginKey)}
		if via == "app" {
			var appID int64
			if err := tx.QueryRow(ctx, `
SELECT app_id, coalesce(installation_id, 0) FROM github_apps WHERE login_key = $1`, loginKey).Scan(&appID, &installationID); err != nil {
				return nil, err
			}
			names = []string{ownerSecretName(appID), appSecretName(appID)}
		}
		for _, name := range names {
			if err := s.secrets.DeleteSecret(ctx, name); err != nil {
				return nil, errVault
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM github_accounts WHERE login_key = $1 AND via = $2`, loginKey, via); err != nil {
			return nil, err
		}
		if err := settings.ReconcileGitHubMode(ctx, tx); err != nil {
			return nil, err
		}
		return []byte{}, nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	if installationID != 0 {
		s.forgetInstallation(installationID)
	}
	return connect.NewResponse(&lgtmv1.DisconnectGitHubResponse{}), nil
}

func disconnectVia(mode lgtmv1.GithubMode) (string, bool) {
	switch mode {
	case lgtmv1.GithubMode_GITHUB_MODE_APP:
		return "app", true
	case lgtmv1.GithubMode_GITHUB_MODE_TOKEN, lgtmv1.GithubMode_GITHUB_MODE_UNSPECIFIED:
		return "token", true
	case lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN:
		return "sign_in", true
	default:
		return "", false
	}
}

// SearchGitHubRepositories lists the repositories of the connected accounts whose name or
// description holds the search text, without case. It asks GitHub at the moment of the call and
// keeps no copy. An account whose token GitHub refuses is marked, and the search goes on with the
// other accounts. A search of that one account alone is refused.
func (s *Service) SearchGitHubRepositories(ctx context.Context, req *connect.Request[lgtmv1.SearchGitHubRepositoriesRequest]) (*connect.Response[lgtmv1.SearchGitHubRepositoriesResponse], error) {
	query := strings.TrimSpace(req.Msg.GetQuery())
	if len(req.Msg.GetQuery()) > maxQueryBytes || !utf8.ValidString(query) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidQuery)
	}
	onlyKey := ""
	if req.Msg.Login != nil {
		if !loginPattern.MatchString(req.Msg.GetLogin()) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidLogin)
		}
		onlyKey = strings.ToLower(req.Msg.GetLogin())
	}
	accounts, _, err := s.accounts(ctx, onlyKey, true)
	if err != nil {
		return nil, publicError(err)
	}
	if onlyKey != "" && len(accounts) == 0 {
		return nil, connect.NewError(connect.CodeNotFound, errNoAccount)
	}
	if len(accounts) == 0 {
		if req.Msg.PageToken != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidPageToken)
		}
		return connect.NewResponse(&lgtmv1.SearchGitHubRepositoriesResponse{}), nil
	}
	cursor := pageCursor{loginKey: accounts[0].key, page: 1}
	if req.Msg.PageToken != nil {
		cursor, err = parsePageToken(req.Msg.GetPageToken())
		if err != nil || (onlyKey != "" && cursor.loginKey != onlyKey) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidPageToken)
		}
	}
	index := accountIndex(accounts, cursor.loginKey)
	if index < 0 {
		// The account of the page token was removed since the last page.
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidPageToken)
	}

	remotes, err := storedRemotes(ctx, s.store)
	if err != nil {
		return nil, publicError(err)
	}
	lowered := strings.ToLower(query)
	reply := &lgtmv1.SearchGitHubRepositoriesResponse{}
	next := &cursor
	for pages := 0; next != nil && pages < maxPagesPerSearch && len(reply.Repositories) < enoughResults; pages++ {
		a := accounts[index]
		repos, more, err := s.page(ctx, a, next.page)
		switch {
		case errors.Is(err, errRefused):
			if onlyKey != "" {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errAccountRefused)
			}
			more = false
		case err != nil:
			return nil, publicError(err)
		}
		for _, r := range repos {
			if !r.usable() || !matches(r, lowered) {
				continue
			}
			reply.Repositories = append(reply.Repositories, repository(a.login, r, remotes))
		}
		switch {
		case more:
			next = &pageCursor{loginKey: a.key, page: next.page + 1}
		case onlyKey == "" && index+1 < len(accounts):
			index++
			next = &pageCursor{loginKey: accounts[index].key, page: 1}
		default:
			next = nil
		}
	}
	if next != nil {
		token := next.token()
		reply.NextPageToken = &token
	}
	return connect.NewResponse(reply), nil
}

// page reads one page of an account's repositories, and stores whether GitHub refused the token.
func (s *Service) page(ctx context.Context, a account, page int) ([]gitHubRepo, bool, error) {
	switch a.via {
	case "app":
		return s.appRepositoryPage(ctx, a, page)
	case "sign_in":
		return s.signInRepositoryPage(ctx, a, page)
	}
	token, found, err := s.secrets.ReadSecret(ctx, secretName(a.key))
	defer clear(token)
	if err != nil {
		return nil, false, errVault
	}
	var repos []gitHubRepo
	more := false
	if found {
		repos, more, err = s.github.repos(ctx, string(token), page)
	} else {
		// An account without a token in OpenBao cannot list, as a refused token cannot.
		err = errRefused
	}
	refused := errors.Is(err, errRefused)
	if err != nil && !refused {
		return nil, false, err
	}
	if refused != a.refused {
		if markErr := s.markRefused(ctx, a, refused); markErr != nil {
			return nil, false, markErr
		}
	}
	return repos, more, err
}

func (s *Service) markRefused(ctx context.Context, checked account, refused bool) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE github_accounts SET refused = $2 WHERE login_key = $1 AND via = 'token' AND connected_at=$3`, checked.key, refused, checked.connectedAt)
		return err
	})
}

// accounts reads the connected accounts in the order of their logins, or only the one of onlyKey.
func (s *Service) accounts(ctx context.Context, onlyKey string, activeOnly bool) ([]account, lgtmv1.GithubMode, error) {
	var accounts []account
	var mode lgtmv1.GithubMode
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		modeInUse, err := readMode(ctx, tx)
		if err != nil {
			return err
		}
		mode = modeInUse
		via := ""
		if activeOnly {
			switch mode {
			case lgtmv1.GithubMode_GITHUB_MODE_APP:
				via = "app"
			case lgtmv1.GithubMode_GITHUB_MODE_TOKEN:
				via = "token"
			case lgtmv1.GithubMode_GITHUB_MODE_SIGN_IN:
				accounts, err = readSignInAccounts(ctx, tx, onlyKey)
				return err
			default:
				return nil
			}
		}
		rows, err := tx.Query(ctx, `
SELECT a.login_key, a.login, a.connected_at, a.refused, a.via, a.kind,
    coalesce(g.app_id, 0), coalesce(g.slug, ''), coalesce(g.installation_id, 0),
    coalesce(g.all_repositories, false), coalesce(g.repository_count, 0), coalesce(g.owner_authorized, false)
FROM github_accounts a LEFT JOIN github_apps g ON a.login_key = g.login_key AND a.via = g.via
WHERE ($1 = '' OR a.login_key = $1) AND ($2 = '' OR a.via = $2) AND a.via <> 'sign_in'
    AND (a.via <> 'app' OR g.installation_id IS NOT NULL)
ORDER BY a.login_key, a.via`, onlyKey, via)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a account
			if err := rows.Scan(&a.key, &a.login, &a.connectedAt, &a.refused, &a.via, &a.kind,
				&a.appID, &a.slug, &a.installationID, &a.allRepositories, &a.repositoryCount, &a.ownerAuthorized); err != nil {
				return err
			}
			accounts = append(accounts, a)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		// The sign-in's installations join the accounts of the mode in use. A search leaves out an
		// installation whose account the mode already lists, so that a page token names one account.
		signedIn, err := readSignInAccounts(ctx, tx, onlyKey)
		if err != nil {
			return err
		}
		for _, a := range signedIn {
			if !activeOnly || accountIndex(accounts, a.key) < 0 {
				accounts = append(accounts, a)
			}
		}
		return nil
	})
	return accounts, mode, err
}

// readMode returns the mode in use: the saved choice while connections of that kind exist, or else
// the token, the App or the sign-in, in that order. Issue 2095.
func readMode(ctx context.Context, q settings.Querier) (lgtmv1.GithubMode, error) {
	app, token, signIn, err := settings.GitHubModes(ctx, q)
	if err != nil {
		return lgtmv1.GithubMode_GITHUB_MODE_UNSPECIFIED, err
	}
	kinds := 0
	for _, connected := range []bool{app, token, signIn} {
		if connected {
			kinds++
		}
	}
	if kinds < 2 {
		// The saved choice decides only between kinds that are both connected.
		return settings.EffectiveGitHubMode(lgtmv1.GithubMode_GITHUB_MODE_UNSPECIFIED, app, token, signIn), nil
	}
	current, err := settings.Read(ctx, q)
	return settings.EffectiveGitHubMode(current.GetGithubMode(), app, token, signIn), err
}

func accountIndex(accounts []account, loginKey string) int {
	for i, a := range accounts {
		if a.key == loginKey {
			return i
		}
	}
	return -1
}

// matches reports whether the repository's full name or description holds the lowered query.
func matches(r gitHubRepo, lowered string) bool {
	if lowered == "" {
		return true
	}
	return strings.Contains(strings.ToLower(r.FullName), lowered) ||
		strings.Contains(strings.ToLower(r.description()), lowered)
}

func repository(login string, r gitHubRepo, remotes map[string]string) *lgtmv1.GitHubRepository {
	out := &lgtmv1.GitHubRepository{
		Login: login, FullName: r.FullName, Private: r.Private, Description: r.description(),
		DefaultBranch: r.DefaultBranch, HttpsLink: r.CloneURL, SshLink: r.SSHURL,
	}
	if at, ok := r.pushedAt(); ok {
		out.PushedAt = timestamppb.New(at)
	}
	if id, ok := storedRepository(remotes, r); ok {
		out.RepositoryId = &id
	}
	return out
}

// pageCursor names the account and the page of GitHub where the next search page starts.
type pageCursor struct {
	loginKey string
	page     int
}

const pageTokenPrefix = "1:"

func (c pageCursor) token() string {
	return base64.RawURLEncoding.EncodeToString([]byte(pageTokenPrefix + c.loginKey + ":" + strconv.Itoa(c.page)))
}

func parsePageToken(raw string) (pageCursor, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return pageCursor{}, errInvalidPageToken
	}
	rest, ok := strings.CutPrefix(string(decoded), pageTokenPrefix)
	if !ok {
		return pageCursor{}, errInvalidPageToken
	}
	loginKey, number, ok := strings.Cut(rest, ":")
	page, err := strconv.Atoi(number)
	if !ok || err != nil || page < 1 || page > maxGitHubPage || !loginPattern.MatchString(loginKey) ||
		loginKey != strings.ToLower(loginKey) {
		return pageCursor{}, errInvalidPageToken
	}
	return pageCursor{loginKey: loginKey, page: page}, nil
}

// validToken accepts 1 to 8,192 visible ASCII characters, which is safe in a header.
func validToken(token string) bool {
	if token == "" || len(token) > maxTokenBytes {
		return false
	}
	for i := 0; i < len(token); i++ {
		if token[i] < 0x21 || token[i] > 0x7e {
			return false
		}
	}
	return true
}

// requestKey returns the one nonempty request key that a change requires.
func requestKey(header http.Header) (string, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	return keys[0], nil
}

// receipt describes a keyed change whose fingerprint is the account's login key.
func receipt(key, procedure, loginKey string) store.Request {
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(loginKey)))
	fingerprint = append(fingerprint, loginKey...)
	const version = 1
	return store.Request{
		Key: key, Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
}
