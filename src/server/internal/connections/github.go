package connections

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// productionAPI is the base address of GitHub's application programming interface (API).
const productionAPI = "https://api.github.com"

const (
	// gitHubTimeout bounds one request to GitHub, from the dial to the end of the body.
	gitHubTimeout = 15 * time.Second
	// maxUserBytes bounds the reply of GET /user.
	maxUserBytes = 256 << 10
	// maxReposBytes bounds one page of GET /user/repos.
	maxReposBytes = 8 << 20
	// reposPerPage is the size of one page that the server asks GitHub for.
	reposPerPage = 100
	// apiVersion is the version of GitHub's REST API that this client reads.
	apiVersion = "2022-11-28"
	// userAgent names the client without naming a person, as GitHub requires a user agent.
	userAgent = "lgtm-studio"
)

// The outcomes of a request to GitHub. None of them carries the token or a value of the reply.
var (
	// errRefused says that GitHub refused the token.
	errRefused = errors.New("GitHub refused the token.")
	// errGitHub says that GitHub could not be reached or answered with an error.
	errGitHub = errors.New("GitHub could not be reached.")
	// errGitHubReply says that GitHub's reply could not be read.
	errGitHubReply = errors.New("GitHub's reply could not be read.")
)

// loginPattern is GitHub's rule for a login: letters, digits and single dashes, at most 39 characters.
var loginPattern = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)

// gitHubClient asks GitHub's API with one token at a time.
type gitHubClient struct {
	base string
	http *http.Client
}

// apiBase checks a base address: HTTPS without a user, query or fragment, or plain HTTP to a
// literal loopback address for a stand-in.
func apiBase(raw string) (string, error) {
	if raw == "" {
		return productionAPI, nil
	}
	invalid := errors.New("The address of GitHub's API is invalid.")
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Hostname() == "" {
		return "", invalid
	}
	switch u.Scheme {
	case "https":
	case "http":
		address, err := netip.ParseAddr(u.Hostname())
		if err != nil || !address.IsLoopback() {
			return "", invalid
		}
	default:
		return "", invalid
	}
	return strings.TrimSuffix(u.Scheme+"://"+u.Host+u.EscapedPath(), "/"), nil
}

func newGitHubClient(base string, client *http.Client) *gitHubClient {
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.MaxIdleConns = 4
		client = &http.Client{Transport: transport}
	}
	bounded := *client
	bounded.Timeout = gitHubTimeout
	// A redirect could carry the token to another address, so none is followed.
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &gitHubClient{base: base, http: &bounded}
}

// get sends one GET with the token and decodes a reply of at most limit bytes into out.
func (c *gitHubClient) get(ctx context.Context, token, path string, query url.Values, limit int64, out any) error {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return errGitHub
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errGitHub
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized:
		return errRefused
	case res.StatusCode == http.StatusForbidden && res.Header.Get("X-RateLimit-Remaining") != "0" &&
		res.Header.Get("Retry-After") == "":
		// GitHub answers 403 to a token without the access that the call needs. A 403 of a
		// rate limit says that the token is good, so it is not a refusal.
		return errRefused
	case res.StatusCode != http.StatusOK:
		return errGitHub
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return errGitHub
	}
	if int64(len(body)) > limit || json.Unmarshal(body, out) != nil {
		return errGitHubReply
	}
	return nil
}

// login returns the login of the token's account.
func (c *gitHubClient) login(ctx context.Context, token string) (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	if err := c.get(ctx, token, "/user", nil, maxUserBytes, &user); err != nil {
		return "", err
	}
	if !loginPattern.MatchString(user.Login) {
		return "", errGitHubReply
	}
	return user.Login, nil
}

// gitHubRepo is one repository of GET /user/repos, as far as the server reads it.
type gitHubRepo struct {
	FullName      string  `json:"full_name"`
	Private       bool    `json:"private"`
	Description   *string `json:"description"`
	DefaultBranch string  `json:"default_branch"`
	CloneURL      string  `json:"clone_url"`
	SSHURL        string  `json:"ssh_url"`
	PushedAt      *string `json:"pushed_at"`
}

// repos returns one page of the repositories that the token reaches, the newest push first.
// The second result says that a further page may exist.
func (c *gitHubClient) repos(ctx context.Context, token string, page int) ([]gitHubRepo, bool, error) {
	query := url.Values{
		"per_page":    {strconv.Itoa(reposPerPage)},
		"page":        {strconv.Itoa(page)},
		"sort":        {"pushed"},
		"affiliation": {"owner,collaborator,organization_member"},
	}
	var repos []gitHubRepo
	if err := c.get(ctx, token, "/user/repos", query, maxReposBytes, &repos); err != nil {
		return nil, false, err
	}
	if len(repos) > reposPerPage {
		return nil, false, errGitHubReply
	}
	return repos, len(repos) == reposPerPage, nil
}

// Limits of the text that a repository of the list carries.
const (
	maxDescriptionBytes = 512
	maxFieldBytes       = 2048
)

// usable reports whether a repository of GitHub's reply has the fields that the list shows.
func (r gitHubRepo) usable() bool {
	for _, field := range []string{r.FullName, r.DefaultBranch, r.CloneURL, r.SSHURL} {
		if field == "" || len(field) > maxFieldBytes || !utf8.ValidString(field) || strings.ContainsRune(field, 0) {
			return false
		}
	}
	return strings.Count(r.FullName, "/") == 1
}

// description returns the repository's description, cut to 512 bytes at a character boundary.
func (r gitHubRepo) description() string {
	if r.Description == nil {
		return ""
	}
	text := strings.ToValidUTF8(strings.ReplaceAll(*r.Description, "\x00", ""), "")
	if len(text) <= maxDescriptionBytes {
		return text
	}
	cut := maxDescriptionBytes
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

// pushedAt returns the time of the last push, or false when GitHub gave none.
func (r gitHubRepo) pushedAt() (time.Time, bool) {
	if r.PushedAt == nil {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, *r.PushedAt)
	return at, err == nil
}
