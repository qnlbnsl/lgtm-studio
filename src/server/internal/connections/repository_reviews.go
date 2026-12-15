package connections

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type reviewPull struct {
	githubPull
	Draft        bool
	User         struct{ Login string }
	ChangedFiles uint32 `json:"changed_files"`
}

type reviewSource struct {
	api               *gitHubClient
	token, repository string
}

func invalidReview() error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New("Choose a pull request and confirm the review you want to post."))
}

func changedReview() error {
	return connect.NewError(connect.CodeFailedPrecondition, errors.New("The pull request changed or closed. Refresh the list and review the current changes."))
}

// Resolve the GitHub repository from Studio on every operation. No URL, account or
// credential supplied by the browser controls the destination of a request.
func (s *Service) reviewSource(ctx context.Context, id string) (reviewSource, error) {
	if id == "" || len(id) > 128 || strings.ContainsRune(id, 0) {
		return reviewSource{}, invalidReview()
	}
	var remote string
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT coalesce(remote,'') FROM repositories WHERE id=$1 AND NOT removed`, id).Scan(&remote)
	})
	if isNoRows(err) || err == nil && remote == "" {
		return reviewSource{}, connect.NewError(connect.CodeFailedPrecondition, errors.New("This repository needs a GitHub remote."))
	}
	if err != nil {
		return reviewSource{}, publicError(err)
	}
	token, repo, err := s.pullCredentials(ctx, "", remote)
	if err != nil {
		return reviewSource{}, err
	}
	if repo == "" || token == "" {
		return reviewSource{}, connect.NewError(connect.CodeFailedPrecondition, errNoAccount)
	}
	return reviewSource{s.github, token, repo}, nil
}

func (s *Service) reviewFailure(err error) error {
	if rate := s.rateLimitError(err); rate != nil {
		return rate
	}
	if hasGitHubStatus(err, http.StatusUnprocessableEntity) {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("GitHub declined this review. Check whether this is your own pull request or a draft."))
	}
	if hasGitHubStatus(err, http.StatusNotFound, http.StatusForbidden) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("Check that Studio’s GitHub account has access to pull requests on this repository."))
	}
	return publicError(err)
}

const reviewPageSize = 25

func (s *Service) ListGitHubPulls(ctx context.Context, req *connect.Request[webv1.ListGitHubPullsRequest]) (*connect.Response[webv1.ListGitHubPullsResponse], error) {
	m := req.Msg
	if m.Page > maxGitHubPage {
		return nil, invalidReview()
	}
	src, err := s.reviewSource(ctx, m.RepositoryId)
	if err != nil {
		return nil, err
	}
	var pulls []reviewPull
	query := url.Values{"state": {"open"}, "sort": {"updated"}, "direction": {"desc"}, "page": {strconv.Itoa(max(1, int(m.Page)))}, "per_page": {strconv.Itoa(reviewPageSize)}}
	if err := src.api.get(ctx, src.token, "/repos/"+src.repository+"/pulls", query, maxReposBytes, &pulls); err != nil {
		return nil, s.reviewFailure(err)
	}
	out := &webv1.ListGitHubPullsResponse{More: len(pulls) == reviewPageSize && m.Page < maxGitHubPage}
	for _, p := range pulls {
		if !src.valid(p) {
			return nil, publicError(errGitHubReply)
		}
		out.Pulls = append(out.Pulls, &webv1.GitHubPull{Target: &webv1.GitHubPullTarget{
			RepositoryId: m.RepositoryId, Repository: src.repository, Number: uint32(p.Number), Head: p.Head.SHA, Base: p.Base.SHA,
		}, Title: p.Title, BaseBranch: p.Base.Ref, Author: p.User.Login, Draft: p.Draft})
	}
	return connect.NewResponse(out), nil
}

func (src reviewSource) valid(p reviewPull) bool {
	return p.Number > 0 && p.Number <= 1<<32-1 && p.State == "open" && !p.Merged && strings.EqualFold(p.Base.Repo.Name, src.repository) &&
		pullCommit.MatchString(p.Head.SHA) && pullCommit.MatchString(p.Base.SHA)
}
func (src reviewSource) path(t *webv1.GitHubPullTarget) string {
	return fmt.Sprintf("/repos/%s/pulls/%d", src.repository, t.Number)
}

func (src reviewSource) check(ctx context.Context, t *webv1.GitHubPullTarget) (reviewPull, error) {
	var p reviewPull
	if t.GetRepository() != src.repository || t.GetNumber() == 0 || !pullCommit.MatchString(t.GetHead()) || !pullCommit.MatchString(t.GetBase()) {
		return p, invalidReview()
	}
	if err := src.api.get(ctx, src.token, src.path(t), nil, maxReposBytes, &p); err != nil {
		return p, err
	}
	if !src.valid(p) || p.Number != uint64(t.Number) || p.Head.SHA != t.Head || p.Base.SHA != t.Base {
		return p, changedReview()
	}
	return p, nil
}

func (s *Service) PrepareGitHubReview(ctx context.Context, req *connect.Request[webv1.PrepareGitHubReviewRequest]) (*connect.Response[webv1.PrepareGitHubReviewResponse], error) {
	t := req.Msg.Target
	src, err := s.reviewSource(ctx, t.GetRepositoryId())
	if err != nil {
		return nil, err
	}
	out, err := src.prepare(ctx, t)
	if err != nil {
		return nil, s.reviewFailure(err)
	}
	return connect.NewResponse(out), nil
}

func validSubmission(m *webv1.SubmitGitHubReviewRequest) bool {
	return m.Confirmed && (m.Event == "COMMENT" && strings.TrimSpace(m.Body) != "" || m.Event == "APPROVE") &&
		len(m.Body) <= 16384 && utf8.ValidString(m.Body) && !strings.ContainsRune(m.Body, 0)
}

// Claim before publishing. GitHub does not accept an idempotency key for
// reviews. Never retry a possibly successful external write inside a database
// transaction, including when the application cannot read GitHub's response.
func (s *Service) claimReview(ctx context.Context, key string, m *webv1.SubmitGitHubReviewRequest) error {
	attempt, err := store.NewID()
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(m)
	if err != nil {
		return invalidReview()
	}
	request := receipt(key, rpc.ConnectionServiceSubmitGitHubReviewProcedure, fmt.Sprintf("%x", sha256.Sum256(encoded)))
	saved, err := s.store.WriteOnce(ctx, request, func(context.Context, *store.Tx) ([]byte, error) { return []byte(attempt), nil })
	if err != nil {
		return err
	}
	if string(saved) != attempt {
		return connect.NewError(connect.CodeAlreadyExists, errors.New("This review was already submitted or is still pending. Check GitHub before sending it again."))
	}
	return nil
}

func (s *Service) SubmitGitHubReview(ctx context.Context, req *connect.Request[webv1.SubmitGitHubReviewRequest]) (*connect.Response[webv1.SubmitGitHubReviewResponse], error) {
	m := req.Msg
	if !validSubmission(m) {
		return nil, invalidReview()
	}
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	src, err := s.reviewSource(ctx, m.Target.GetRepositoryId())
	if err != nil {
		return nil, err
	}
	if err := s.claimReview(ctx, key, m); err != nil {
		return nil, publicError(err)
	}
	out, err := src.submit(ctx, m)
	if err != nil {
		return nil, s.reviewFailure(err)
	}
	return connect.NewResponse(out), nil
}

func (src reviewSource) submit(ctx context.Context, m *webv1.SubmitGitHubReviewRequest) (*webv1.SubmitGitHubReviewResponse, error) {
	if !validSubmission(m) {
		return nil, invalidReview()
	}
	p, err := src.check(ctx, m.Target)
	if err != nil {
		return nil, err
	}
	if p.Draft && m.Event == "APPROVE" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("A draft cannot be approved."))
	}
	var reply struct {
		ID     uint64
		Commit string `json:"commit_id"`
	}
	body := map[string]string{"event": m.Event, "commit_id": m.Target.Head, "body": m.Body}
	if err := src.api.post(ctx, src.token, src.path(m.Target)+"/reviews", body, &reply); err != nil {
		return nil, err
	}
	if reply.ID == 0 || reply.Commit != m.Target.Head {
		return nil, errGitHubReply
	}
	return &webv1.SubmitGitHubReviewResponse{ReviewUrl: fmt.Sprintf("https://github.com/%s/pull/%d#pullrequestreview-%d", src.repository, p.Number, reply.ID)}, nil
}
