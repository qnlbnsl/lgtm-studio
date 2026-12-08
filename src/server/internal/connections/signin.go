package connections

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The shared LGTM Studio GitHub App, which the owner registered on 2026-12-07. A client identifier
// is public, and the device flow needs no client secret and no private key. A self-hosted server
// that wants its own App sets LGTM_GITHUB_APP_CLIENT_ID and LGTM_GITHUB_APP_SLUG.
const (
	DefaultSignInClientID = "Iv23lifTdzOZ7AC781Q5"
	DefaultSignInSlug     = "lgtm-studio"
)

// The bounds of a device sign-in.
const (
	// deviceGrant is the grant type of GitHub's device flow.
	deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"
	// slowDownStep is the number of seconds that GitHub's slow_down adds to the polling interval.
	slowDownStep = 5
	// maxSignInInterval and maxSignInLife bound GitHub's interval and the life of a code, in
	// seconds.
	maxSignInInterval = 120
	maxSignInLife     = 60 * 60
	// maxSignIns bounds the sign-ins that the server holds at once.
	maxSignIns = 32
	// endedSignInLife is how long the server keeps a sign-in that ended, so that the website can
	// read its last state.
	endedSignInLife = 15 * time.Minute
	// finishTimeout bounds the work after GitHub approved: the person's account, the addresses and
	// the writes.
	finishTimeout = 30 * time.Second
)

var (
	clientIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	slugPattern     = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,98}[a-z0-9])?$`)
	userCodePattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,32}$`)
	signInIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

	errNoSignIn       = errors.New("The sign-in was not found.")
	errSignInStart    = errors.New("GitHub did not start a sign-in.")
	errSignInDisabled = errors.New("The server's GitHub App does not allow a device sign-in.")
)

// ValidSignInClientID reports whether a client identifier of a GitHub App can be used.
func ValidSignInClientID(id string) bool { return clientIDPattern.MatchString(id) }

// ValidSignInSlug reports whether a slug of a GitHub App can be used.
func ValidSignInSlug(slug string) bool { return slugPattern.MatchString(slug) }

// pendingSignIn is one device sign-in that StartGitHubSignIn started. The device code stays in
// memory and is never logged or returned.
type pendingSignIn struct {
	session    [32]byte
	hasSession bool
	deviceCode string
	cancel     context.CancelFunc
	// The fields below change under signIns.mu.
	state   lgtmv1.GithubSignInState
	login   string
	endedAt time.Time
	// finishing says that GitHub approved and the server is storing the sign-in, which a cancel no
	// longer stops.
	finishing bool
}

// signIns holds the device sign-ins of the service.
type signIns struct {
	mu      sync.Mutex
	pending map[string]*pendingSignIn
	// tokenMu serializes the renewals of the sign-in's token, because GitHub consumes a refresh
	// token when it renews.
	tokenMu sync.Mutex
	// polls tracks the polling of each sign-in, so that the server waits for a sign-in that is
	// finishing before it closes the store. Issue 2097.
	polls sync.WaitGroup
	// stopped says that RunSignIns waits for the polls, so no new sign-in starts. It changes under
	// mu.
	stopped bool
}

// errStopping says that the server is stopping and starts no sign-in.
var errStopping = errors.New("The server is stopping. Sign in to GitHub again when it is back.")

// RunSignIns waits for the end of the context, then for the sign-ins that are still polling or
// storing their tokens. Composition runs it as one of the server's workers, so the store closes
// only after a sign-in that GitHub approved has written.
func (s *Service) RunSignIns(ctx context.Context) {
	<-ctx.Done()
	s.signIns.mu.Lock()
	s.signIns.stopped = true
	s.signIns.mu.Unlock()
	s.signIns.polls.Wait()
}

// installLink is the address of the App's installation page.
func (s *Service) installLink() string {
	return s.web.base + "/apps/" + s.signInSlug + "/installations/new"
}

// StartGitHubSignIn asks GitHub for a device code and polls GitHub in the background, in a poll
// that RunSignIns waits for.
func (s *Service) StartGitHubSignIn(ctx context.Context, _ *connect.Request[lgtmv1.StartGitHubSignInRequest]) (*connect.Response[lgtmv1.StartGitHubSignInResponse], error) {
	var reply struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int64  `json:"expires_in"`
		Interval        int64  `json:"interval"`
		Error           string `json:"error"`
	}
	form := url.Values{"client_id": {s.signInClientID}}
	err := s.web.do(ctx, http.MethodPost, "", "/login/device/code", "application/x-www-form-urlencoded",
		strings.NewReader(form.Encode()), maxUserBytes, &reply)
	if err != nil {
		s.log("GitHub did not start a sign-in.")
		return nil, connect.NewError(connect.CodeUnavailable, errSignInStart)
	}
	if reply.Error == "device_flow_disabled" {
		s.log("The GitHub App does not allow a device sign-in.")
		return nil, connect.NewError(connect.CodeUnavailable, errSignInDisabled)
	}
	if reply.Error != "" || !validToken(reply.DeviceCode) || !userCodePattern.MatchString(reply.UserCode) ||
		!s.validVerificationURI(reply.VerificationURI) ||
		reply.ExpiresIn <= 0 || reply.ExpiresIn > maxSignInLife || reply.Interval < 0 || reply.Interval > maxSignInInterval {
		s.log("GitHub's answer to a new sign-in could not be read.")
		return nil, connect.NewError(connect.CodeUnavailable, errSignInStart)
	}
	interval := max(reply.Interval, 1)
	id, err := store.NewID()
	if err != nil {
		return nil, publicError(err)
	}
	now := s.now()
	poll, cancel := context.WithCancel(s.life)
	pending := &pendingSignIn{deviceCode: reply.DeviceCode, cancel: cancel, state: lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_WAITING}
	if s.session != nil {
		pending.session, pending.hasSession = s.session(ctx)
	}
	s.signIns.mu.Lock()
	if s.signIns.stopped {
		s.signIns.mu.Unlock()
		cancel()
		return nil, connect.NewError(connect.CodeUnavailable, errStopping)
	}
	s.pruneSignIns(now)
	s.signIns.pending[id] = pending
	// The poll is added under the lock that RunSignIns takes before it waits.
	s.signIns.polls.Go(func() { s.pollSignIn(poll, id, pending, interval, reply.ExpiresIn) })
	s.signIns.mu.Unlock()
	s.log("A GitHub sign-in started.", "sign_in_id", id)
	return connect.NewResponse(&lgtmv1.StartGitHubSignInResponse{
		SignInId: id, UserCode: reply.UserCode, VerificationUri: reply.VerificationURI,
		ExpiresAt: timestamppb.New(now.Add(time.Duration(reply.ExpiresIn) * time.Second)), IntervalSeconds: uint32(interval),
		InstallLink: s.installLink(),
	}), nil
}

// validVerificationURI accepts an HTTPS address, or an address on GitHub's configured base, so that
// the website never opens an address of another scheme.
func (s *Service) validVerificationURI(raw string) bool {
	if len(raw) > maxFieldBytes || !validToken(raw) {
		return false
	}
	if strings.HasPrefix(raw, s.web.base+"/") {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil
}

// pruneSignIns removes the sign-ins that ended long ago, and the oldest ones when the server holds
// too many. The caller holds signIns.mu.
func (s *Service) pruneSignIns(now time.Time) {
	for id, pending := range s.signIns.pending {
		if !pending.endedAt.IsZero() && now.Sub(pending.endedAt) > endedSignInLife {
			delete(s.signIns.pending, id)
		}
	}
	for len(s.signIns.pending) >= maxSignIns {
		// The identifiers are version 7 UUIDs, so the smallest is the oldest.
		oldest := ""
		for id := range s.signIns.pending {
			if oldest == "" || id < oldest {
				oldest = id
			}
		}
		s.signIns.pending[oldest].cancel()
		delete(s.signIns.pending, oldest)
	}
}

// findSignIn returns a sign-in that the calling website session started.
func (s *Service) findSignIn(ctx context.Context, id string) (*pendingSignIn, error) {
	if !signInIDPattern.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The sign-in identifier is invalid."))
	}
	var session [32]byte
	var hasSession bool
	if s.session != nil {
		session, hasSession = s.session(ctx)
	}
	s.signIns.mu.Lock()
	pending := s.signIns.pending[id]
	s.signIns.mu.Unlock()
	if pending == nil || pending.hasSession != hasSession || pending.session != session {
		return nil, connect.NewError(connect.CodeNotFound, errNoSignIn)
	}
	return pending, nil
}

// GetGitHubSignIn returns the state of a sign-in that this website session started.
func (s *Service) GetGitHubSignIn(ctx context.Context, req *connect.Request[lgtmv1.GetGitHubSignInRequest]) (*connect.Response[lgtmv1.GetGitHubSignInResponse], error) {
	pending, err := s.findSignIn(ctx, req.Msg.GetSignInId())
	if err != nil {
		return nil, err
	}
	s.signIns.mu.Lock()
	reply := &lgtmv1.GetGitHubSignInResponse{State: pending.state}
	if pending.state == lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_SIGNED_IN {
		login := pending.login
		reply.Login = &login
	}
	s.signIns.mu.Unlock()
	return connect.NewResponse(reply), nil
}

// CancelGitHubSignIn stops a waiting sign-in. A sign-in that already ended keeps its state.
func (s *Service) CancelGitHubSignIn(ctx context.Context, req *connect.Request[lgtmv1.CancelGitHubSignInRequest]) (*connect.Response[lgtmv1.CancelGitHubSignInResponse], error) {
	pending, err := s.findSignIn(ctx, req.Msg.GetSignInId())
	if err != nil {
		return nil, err
	}
	s.signIns.mu.Lock()
	finishing := pending.finishing
	s.signIns.mu.Unlock()
	if !finishing && s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_FAILED, "") {
		s.log("A GitHub sign-in was canceled.", "sign_in_id", req.Msg.GetSignInId())
	}
	return connect.NewResponse(&lgtmv1.CancelGitHubSignInResponse{}), nil
}

// endSignIn moves a waiting sign-in to its final state and stops its polling. It reports false
// when the sign-in had already ended.
func (s *Service) endSignIn(pending *pendingSignIn, state lgtmv1.GithubSignInState, login string) bool {
	s.signIns.mu.Lock()
	defer s.signIns.mu.Unlock()
	if pending.state != lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_WAITING {
		return false
	}
	pending.state, pending.login, pending.endedAt = state, login, s.now()
	pending.deviceCode = ""
	pending.cancel()
	return true
}

// deviceTokenReply is GitHub's answer to a poll of the device flow or to a renewal.
type deviceTokenReply struct {
	Token          string `json:"access_token"`
	Seconds        int64  `json:"expires_in"`
	RefreshToken   string `json:"refresh_token"`
	RefreshSeconds int64  `json:"refresh_token_expires_in"`
	Interval       int64  `json:"interval"`
	Error          string `json:"error"`
}

// pollSignIn asks GitHub at the interval whether the person approved, until the code expires, the
// person denies, the website cancels or the server stops.
func (s *Service) pollSignIn(ctx context.Context, id string, pending *pendingSignIn, interval, life int64) {
	deadline := time.Now().Add(time.Duration(life) * s.pollUnit)
	for {
		timer := time.NewTimer(time.Duration(interval) * s.pollUnit)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_FAILED, "")
			return
		case <-timer.C:
		}
		if time.Now().After(deadline) {
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_EXPIRED, "")
			s.log("A GitHub sign-in expired.", "sign_in_id", id)
			return
		}
		s.signIns.mu.Lock()
		deviceCode := pending.deviceCode
		s.signIns.mu.Unlock()
		if deviceCode == "" {
			return
		}
		var reply deviceTokenReply
		form := url.Values{"client_id": {s.signInClientID}, "device_code": {deviceCode}, "grant_type": {deviceGrant}}
		err := s.web.do(ctx, http.MethodPost, "", "/login/oauth/access_token", "application/x-www-form-urlencoded",
			strings.NewReader(form.Encode()), maxUserBytes, &reply)
		switch {
		case ctx.Err() != nil:
			continue
		case err != nil:
			// GitHub could not be reached. The next poll tries again until the code expires.
			continue
		}
		switch reply.Error {
		case "authorization_pending":
			continue
		case "slow_down":
			interval += slowDownStep
			if reply.Interval > interval && reply.Interval <= maxSignInInterval {
				interval = reply.Interval
			}
			continue
		case "expired_token":
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_EXPIRED, "")
			s.log("A GitHub sign-in expired.", "sign_in_id", id)
			return
		case "access_denied":
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_DENIED, "")
			s.log("The person denied a GitHub sign-in.", "sign_in_id", id)
			return
		case "":
		default:
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_FAILED, "")
			s.log("GitHub refused a sign-in.", "sign_in_id", id)
			return
		}
		tokens, ok := s.readTokenReply(reply)
		if !ok {
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_FAILED, "")
			s.log("GitHub's tokens of a sign-in could not be read.", "sign_in_id", id)
			return
		}
		s.signIns.mu.Lock()
		if pending.state != lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_WAITING {
			// The sign-in was canceled while GitHub answered.
			s.signIns.mu.Unlock()
			return
		}
		pending.finishing = true
		s.signIns.mu.Unlock()
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishTimeout)
		login, err := s.finishSignIn(finish, tokens)
		cancel()
		if err != nil {
			s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_FAILED, "")
			s.log("A GitHub sign-in could not be stored.", "sign_in_id", id)
			return
		}
		s.endSignIn(pending, lgtmv1.GithubSignInState_GITHUB_SIGN_IN_STATE_SIGNED_IN, login)
		s.log("A GitHub sign-in succeeded.", "sign_in_id", id)
		return
	}
}

// readTokenReply checks GitHub's tokens. A token without an expiry, from an App whose tokens do not
// expire, keeps a zero expiry and no refresh token.
func (s *Service) readTokenReply(reply deviceTokenReply) (ownerTokens, bool) {
	const yearInSeconds = 366 * 24 * 60 * 60
	if !validToken(reply.Token) {
		return ownerTokens{}, false
	}
	now := s.now()
	tokens := ownerTokens{Token: reply.Token}
	if reply.Seconds == 0 && reply.RefreshToken == "" {
		return tokens, true
	}
	if reply.Seconds <= 0 || reply.Seconds > yearInSeconds || !validToken(reply.RefreshToken) ||
		reply.RefreshSeconds <= 0 || reply.RefreshSeconds > yearInSeconds {
		return ownerTokens{}, false
	}
	tokens.ExpiresAt = now.Add(time.Duration(reply.Seconds) * time.Second)
	tokens.RefreshToken = reply.RefreshToken
	tokens.RefreshExpiresAt = now.Add(time.Duration(reply.RefreshSeconds) * time.Second)
	return tokens, true
}
