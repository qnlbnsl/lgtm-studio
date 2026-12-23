package publish

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sync/errgroup"
)

var (
	errGitHub    = errors.New("GitHub could not publish the branch.")
	errTree      = errors.New("GitHub's tree differs from the local tree.")
	errRateLimit = errors.New("GitHub's rate limit stopped the push.")
)

const maxGitHubRateWait = 15 * time.Minute

type github struct {
	root, token, account string
	expiry               time.Time
	client               *http.Client
}

func newGitHub(credentials *linkv1.GetPushTokenResponse) (*github, error) {
	base := credentials.GetApiBase()
	if base == "" {
		base = "https://api.github.com"
	}
	parsed, err := url.Parse(base)
	slug := credentials.GetRepository()
	if err != nil || !repositorySlug(slug) || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		!(parsed.Scheme == "https" && parsed.Host == "api.github.com" ||
			(parsed.Scheme == "https" || parsed.Scheme == "http") && loopback(parsed.Hostname())) {
		return nil, errRemoteChange
	}
	owner, _, _ := strings.Cut(slug, "/")
	return &github{
		root: strings.TrimRight(base, "/") + "/repos/" + slug, token: credentials.GetToken(), account: owner,
		expiry: credentials.GetExpiresAt().AsTime(),
		client: &http.Client{
			Timeout: 2 * time.Minute,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

type githubResponseError struct {
	status  int
	message string
}

func (e *githubResponseError) Error() string { return errGitHub.Error() }

func (api *github) call(ctx context.Context, method, path string, body, result any) error {
	if api.token == "" || !api.expiry.After(time.Now()) {
		return errExpired
	}
	var payload io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return errGitHub
		}
		payload = bytes.NewReader(data)
	}
	request, err := http.NewRequestWithContext(ctx, method, api.root+path, payload)
	if err != nil {
		return errGitHub
	}
	request.Header.Set("Authorization", "Bearer "+api.token)
	request.Header.Set("Accept", "application/vnd.github+json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := api.client.Do(request)
	if err != nil {
		return errGitHub
	}
	defer response.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(response.Body, 1<<20))
	switch {
	case response.StatusCode >= 200 && response.StatusCode < 300:
		if result != nil && decoder.Decode(result) != nil {
			return errGitHub
		}
		return nil
	case response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusNotFound:
		return &pushFailure{
			sentence: fmt.Sprintf("GitHub refused the App of %s.", api.account),
			reason:   linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED,
		}
	case response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusTooManyRequests:
		if delay, limited := rateDelay(response.Header, time.Now()); limited {
			_ = response.Body.Close()
			return waitForRateLimit(ctx, delay)
		}
		return errGitHub
	default:
		var detail struct{ Message string }
		_ = decoder.Decode(&detail)
		return &githubResponseError{status: response.StatusCode, message: detail.Message}
	}
}

// WaitForRateLimit honors a rate-limit delay returned with a token or an API request.
func WaitForRateLimit(ctx context.Context, header http.Header) error {
	delay, _ := rateDelay(header, time.Now())
	return waitForRateLimit(ctx, delay)
}

func waitForRateLimit(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return errRateLimit
	case <-ctx.Done():
		return ctx.Err()
	}
}

func rateDelay(header http.Header, now time.Time) (time.Duration, bool) {
	if retry := header.Get("Retry-After"); retry != "" {
		if seconds, err := strconv.ParseInt(retry, 10, 64); err == nil {
			return time.Second * time.Duration(min(max(seconds, 0), int64(maxGitHubRateWait/time.Second))), true
		}
		if retryAt, err := http.ParseTime(retry); err == nil {
			return min(max(retryAt.Sub(now), 0), maxGitHubRateWait), true
		}
	}
	if reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		return min(max(time.Unix(reset, 0).Sub(now), 0), maxGitHubRateWait), true
	}
	return 0, false
}

func (repo repository) publish(ctx context.Context, target transfer, tip string, credentials *linkv1.GetPushTokenResponse) (*linkv1.PushBranchResult, error) {
	api, err := newGitHub(credentials)
	if err != nil {
		return nil, err
	}
	previous, err := target.fetch(ctx)
	if err != nil {
		// Git's HTTP transport does not expose the status as a structured error.
		if apiErr := api.call(ctx, http.MethodGet, "", nil, nil); apiErr != nil {
			return nil, apiErr
		}
		return nil, err
	}
	commits, err := repo.commitsToPublish(ctx, tip, target)
	if err != nil {
		return nil, err
	}
	copies, err := repo.published(ctx)
	if err != nil {
		return nil, err
	}
	for _, local := range commits {
		if _, published := copies.known[local]; published {
			continue
		}
		published, err := repo.publishCommit(ctx, api, copies, local)
		if err != nil {
			return nil, err
		}
		copies.add(local, published)
	}
	publishedTip := copies.mapped(tip)
	if target.publication != nil {
		target.publication.mappings = copies.new
	}
	if previous != publishedTip {
		if err := target.beforeCheckoutPush(ctx, publishedTip); err != nil {
			return nil, err
		}
		if err := api.move(ctx, target.branch, publishedTip, previous != "" || target.publication != nil); err != nil {
			return nil, err
		}
		if target.publication != nil {
			target.publication.updated = true
		}
		if err := target.confirm(ctx, publishedTip); err != nil {
			// Recover a typed refusal if Git could not read the updated ref.
			if apiErr := api.call(ctx, http.MethodGet, "", nil, nil); apiErr != nil {
				return nil, apiErr
			}
			return nil, err
		}
	}
	if err := repo.savePublished(ctx, copies); err != nil {
		return nil, err
	}
	return &linkv1.PushBranchResult{RemoteCommit: publishedTip, Published: uint32(len(copies.new))}, nil
}

func (api *github) move(ctx context.Context, branch, tip string, existing bool) error {
	var err error
	if existing {
		path := "/git/refs/heads/" + url.PathEscape(strings.TrimPrefix(branch, "refs/heads/"))
		err = api.call(ctx, http.MethodPatch, path, struct {
			SHA   string `json:"sha"`
			Force bool   `json:"force"`
		}{SHA: tip}, nil)
	} else {
		err = api.call(ctx, http.MethodPost, "/git/refs", struct {
			Ref string `json:"ref"`
			SHA string `json:"sha"`
		}{Ref: branch, SHA: tip}, nil)
	}
	var failure *githubResponseError
	if errors.As(err, &failure) {
		message := strings.ToLower(failure.message)
		if strings.Contains(message, "fast forward") || strings.Contains(message, "fast-forward") ||
			strings.Contains(message, "already exists") || existing && failure.status == http.StatusConflict {
			return errRemoteMoved
		}
	}
	return err
}

type treeEntry struct {
	Path string  `json:"path"`
	Mode string  `json:"mode"`
	Type string  `json:"type"`
	SHA  *string `json:"sha"`
}

func (repo repository) publishCommit(ctx context.Context, api *github, copies copies, local string) (string, error) {
	original, err := repo.readCommit(ctx, local)
	if err != nil {
		return "", err
	}
	var parent, baseTree string
	if len(original.parents) > 0 {
		parent = original.parents[0]
		var err error
		baseTree, err = repo.output(ctx, "rev-parse", "--verify", parent+"^{tree}")
		if err != nil || !objectID(baseTree) {
			return "", errHistory
		}
		// A published parent has the same tree ID as its local original.
	}
	entries, err := repo.changes(ctx, local, parent)
	if err != nil {
		return "", err
	}
	if err := repo.uploadBlobs(ctx, api, entries); err != nil {
		return "", err
	}

	var tree struct{ SHA string }
	if err := api.call(ctx, http.MethodPost, "/git/trees", struct {
		BaseTree string      `json:"base_tree,omitempty"`
		Tree     []treeEntry `json:"tree"`
	}{baseTree, entries}, &tree); err != nil {
		return "", err
	}
	if tree.SHA != original.tree {
		return "", errTree
	}

	var published struct {
		SHA          string
		Verification struct {
			Verified bool
			Reason   string
		}
	}
	if err := api.call(ctx, http.MethodPost, "/git/commits", struct {
		Message string   `json:"message"`
		Tree    string   `json:"tree"`
		Parents []string `json:"parents"`
	}{string(original.message), tree.SHA, copies.parents(original.parents)}, &published); err != nil {
		return "", err
	}
	if !published.Verification.Verified {
		reason := published.Verification.Reason
		if reason == "" {
			reason = "unknown"
		}
		return "", fmt.Errorf("GitHub did not sign the commit: %s.", reason)
	}
	if !objectID(published.SHA) {
		return "", errGitHub
	}
	return published.SHA, nil
}

func (repo repository) uploadBlobs(ctx context.Context, api *github, entries []treeEntry) error {
	for batch := range slices.Chunk(entries, 4) {
		var blobs errgroup.Group
		for _, entry := range batch {
			if entry.Type == "blob" && entry.SHA != nil {
				blobs.Go(func() error { return repo.uploadBlob(ctx, api, entry) })
			}
		}
		if err := blobs.Wait(); err != nil {
			return err
		}
	}
	return nil
}

func (repo repository) changes(ctx context.Context, id, parent string) ([]treeEntry, error) {
	args := []string{"diff-tree", "-r", "--raw", "--no-renames", "-z", "--no-commit-id", "--no-abbrev"}
	if parent == "" {
		args = append(args, "--root", id)
	} else {
		args = append(args, parent, id)
	}
	out, err := repo.output(ctx, args...)
	if err != nil {
		return nil, errHistory
	}
	entries := []treeEntry{}
	for out != "" {
		header, rest, hasHeader := strings.Cut(out, "\x00")
		path, rest, hasPath := strings.Cut(rest, "\x00")
		fields := strings.Fields(header)
		if !hasHeader || !hasPath || path == "" || !utf8.ValidString(path) ||
			len(fields) != 5 || !strings.HasPrefix(fields[0], ":") {
			return nil, errHistory
		}
		entry := treeEntry{Path: path, Mode: fields[1], Type: "blob"}
		if fields[4] == "D" {
			entry.Mode = strings.TrimPrefix(fields[0], ":")
		} else {
			sha := fields[3]
			if !objectID(sha) {
				return nil, errHistory
			}
			entry.SHA = &sha
		}
		if entry.Mode == "160000" {
			entry.Type = "commit"
		}
		entries = append(entries, entry)
		out = rest
	}
	return entries, nil
}

func (repo repository) uploadBlob(ctx context.Context, api *github, entry treeEntry) error {
	blob, err := repo.gitCommand(ctx, "cat-file", "blob", *entry.SHA).Output()
	if err != nil {
		return errHistory
	}
	var result struct{ SHA string }
	err = api.call(ctx, http.MethodPost, "/git/blobs", struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}{base64.StdEncoding.EncodeToString(blob), "base64"}, &result)
	if err != nil {
		return err
	}
	if result.SHA != *entry.SHA {
		return errTree
	}
	return nil
}
