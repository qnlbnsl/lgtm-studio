// Package connections connects the owner's GitHub accounts and searches their repositories.
//
// The server checks a personal access token with GitHub's application programming interface
// (API), names the account after its login, and keeps the token in OpenBao. The database holds
// only the login, the time of the connection, and whether GitHub refused the token at the last
// search. A token never reaches a client, an agent, a log line or a reply. It is used only to
// list repositories; a clone uses the machine's own Git settings and keys.
package connections

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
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
	// HTTP sends the requests to GitHub. Nil means a client of this package.
	HTTP *http.Client
}

// Limits of the requests.
const (
	maxTokenBytes = 1024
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
	store   *store.Store
	secrets Secrets
	github  *gitHubClient
}

var _ lgtmv1connect.ConnectionServiceHandler = (*Service)(nil)

// NewService returns the Connection service. It refuses a base address of GitHub's API that is
// not HTTPS, except plain HTTP to a literal loopback address for a stand-in.
func NewService(s *store.Store, secrets Secrets, options Options) (*Service, error) {
	base, err := apiBase(options.APIBase)
	if err != nil {
		return nil, err
	}
	return &Service{store: s, secrets: secrets, github: newGitHubClient(base, options.HTTP)}, nil
}

// account is one row of github_accounts.
type account struct {
	key         string
	login       string
	connectedAt time.Time
	refused     bool
}

func (a account) message() *lgtmv1.GitHubAccount {
	return &lgtmv1.GitHubAccount{Login: a.login, ConnectedAt: timestamppb.New(a.connectedAt), Refused: a.refused}
}

// secretName names the OpenBao entry of an account's token.
func secretName(loginKey string) string { return "github/" + loginKey }

// ListGitHubAccounts returns the connected accounts in the order of their logins.
func (s *Service) ListGitHubAccounts(ctx context.Context, _ *connect.Request[lgtmv1.ListGitHubAccountsRequest]) (*connect.Response[lgtmv1.ListGitHubAccountsResponse], error) {
	accounts, err := s.accounts(ctx, "")
	if err != nil {
		return nil, publicError(err)
	}
	reply := &lgtmv1.ListGitHubAccountsResponse{}
	for _, a := range accounts {
		reply.Accounts = append(reply.Accounts, a.message())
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
	login, err := s.github.login(ctx, token)
	if err != nil {
		return nil, publicError(err)
	}
	loginKey := strings.ToLower(login)
	// The fingerprint names the account and not the token, so no part of the token reaches the
	// receipt. A retry with the same key and a token of the same account returns the receipt and
	// writes nothing, and a key of another request writes nothing either. The token is written
	// only by the first call of a key, under the lock of the account's login and before the row
	// commits, so a stored account always had a token.
	write := receipt(key, lgtmv1connect.ConnectionServiceConnectGitHubProcedure, loginKey)
	wroteNew := false
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := lockLogin(ctx, tx, loginKey); err != nil {
			return nil, err
		}
		var a account
		var inserted bool
		err := tx.QueryRow(ctx, `
INSERT INTO github_accounts (login_key, login, connected_at, refused)
VALUES ($1, $2, clock_timestamp(), false)
ON CONFLICT (login_key) DO UPDATE SET login = EXCLUDED.login, connected_at = EXCLUDED.connected_at, refused = false
RETURNING login_key, login, connected_at, refused, xmax = 0`, loginKey, login).Scan(&a.key, &a.login, &a.connectedAt, &a.refused, &inserted)
		if err != nil {
			return nil, err
		}
		if err := s.secrets.WriteSecret(ctx, secretName(loginKey), []byte(token)); err != nil {
			return nil, errVault
		}
		wroteNew = inserted
		return proto.Marshal(&lgtmv1.ConnectGitHubResponse{Account: a.message()})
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
	write := receipt(key, lgtmv1connect.ConnectionServiceDisconnectGitHubProcedure, loginKey)
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		var found string
		err := tx.QueryRow(ctx, `SELECT login_key FROM github_accounts WHERE login_key = $1 FOR UPDATE`, loginKey).Scan(&found)
		if err != nil {
			if isNoRows(err) {
				return nil, errNoAccount
			}
			return nil, err
		}
		// The token goes first. When its deletion fails, the account stays, and the owner can
		// remove it again.
		if err := s.secrets.DeleteSecret(ctx, secretName(loginKey)); err != nil {
			return nil, errVault
		}
		if _, err := tx.Exec(ctx, `DELETE FROM github_accounts WHERE login_key = $1`, loginKey); err != nil {
			return nil, err
		}
		return []byte{}, nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.DisconnectGitHubResponse{}), nil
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
	accounts, err := s.accounts(ctx, onlyKey)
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
		if markErr := s.markRefused(ctx, a.key, refused); markErr != nil {
			return nil, false, markErr
		}
	}
	return repos, more, err
}

func (s *Service) markRefused(ctx context.Context, loginKey string, refused bool) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE github_accounts SET refused = $2 WHERE login_key = $1`, loginKey, refused)
		return err
	})
}

// accounts reads the connected accounts in the order of their logins, or only the one of onlyKey.
func (s *Service) accounts(ctx context.Context, onlyKey string) ([]account, error) {
	var accounts []account
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT login_key, login, connected_at, refused FROM github_accounts
WHERE $1 = '' OR login_key = $1
ORDER BY login_key`, onlyKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a account
			if err := rows.Scan(&a.key, &a.login, &a.connectedAt, &a.refused); err != nil {
				return err
			}
			accounts = append(accounts, a)
		}
		return rows.Err()
	})
	return accounts, err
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

// validToken accepts 1 to 1,024 visible ASCII characters, which is safe in a header.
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
