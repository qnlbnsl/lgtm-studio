package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

type PreparedMergePull struct {
	Delivery *webv1.ProjectMerge_GitHub
	Commit   string
}

type PullMerge struct {
	Commit  string
	Refusal string
	State   string
}

type githubPull struct {
	Number   uint64 `json:"number"`
	State    string `json:"state"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Merged   bool   `json:"merged"`
	MergedAt string `json:"merged_at"`
	Commit   string `json:"merge_commit_sha"`
	Head     pullRef
	Base     pullRef
}

type pullRef struct {
	Ref  string `json:"ref"`
	SHA  string `json:"sha"`
	Repo struct {
		Name string `json:"full_name"`
	}
}

var pullCommit = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)

func (p githubPull) matches(repository string, expected PullRequest) bool {
	return p.Number != 0 && p.Head.Ref == expected.Head && p.Base.Ref == expected.Base &&
		(p.Head.Repo.Name == "" || strings.EqualFold(p.Head.Repo.Name, repository)) &&
		(p.Base.Repo.Name == "" || strings.EqualFold(p.Base.Repo.Name, repository))
}

// PrepareMergePull opens the review after a successful push, or finds the matching open pull
// request when retrying a write or re-preparing a review.
func (s *Service) PrepareMergePull(ctx context.Context, projectID, remote string, pull PullRequest, published string) (PreparedMergePull, error) {
	token, repository, err := s.pullCredentials(ctx, projectID, remote)
	if err != nil {
		return PreparedMergePull{}, err
	}
	path := "/repos/" + repository + "/pulls"
	owner, _, _ := strings.Cut(repository, "/")
	query := url.Values{"state": {"all"}, "head": {owner + ":" + pull.Head}, "base": {pull.Base}}
	var existing []githubPull
	if err := s.github.get(ctx, token, path, query, maxReposBytes, &existing); err != nil {
		return PreparedMergePull{}, publicError(err)
	}
	var merged PreparedMergePull
	for _, candidate := range existing {
		if !candidate.matches(repository, pull) {
			continue
		}
		if candidate.State == "open" {
			return PreparedMergePull{Delivery: candidate.delivery(repository, "OPEN")}, nil
		}
		if merged.Delivery == nil && candidate.MergedAt != "" && candidate.Head.SHA == published && pullCommit.MatchString(candidate.Commit) {
			merged = PreparedMergePull{Delivery: candidate.delivery(repository, "MERGED"), Commit: candidate.Commit}
		}
	}
	if merged.Delivery != nil {
		return merged, nil
	}
	var created githubPull
	if err := s.openPullRequest(ctx, token, repository, pull, &created); err != nil {
		return PreparedMergePull{}, err
	}
	if !created.matches(repository, pull) || created.State != "open" {
		return PreparedMergePull{}, publicError(errGitHubReply)
	}
	return PreparedMergePull{Delivery: created.delivery(repository, "OPEN")}, nil
}

func (p githubPull) delivery(repository, state string) *webv1.ProjectMerge_GitHub {
	return &webv1.ProjectMerge_GitHub{
		Number: p.Number, Url: productionWeb + "/" + repository + "/pull/" + strconv.FormatUint(p.Number, 10),
		State: state, Title: p.Title, Body: p.Body,
	}
}

// MergeReviewPull uses the effective project identity for the merge, with the published head as
// a precondition. GitHub transport failures leave the outcome open for reconciliation.
func (s *Service) MergeReviewPull(ctx context.Context, projectID, remote string, number uint64, expected PullRequest, head string) (PullMerge, error) {
	token, repository, err := s.pullCredentials(ctx, projectID, remote)
	if err != nil {
		return PullMerge{}, err
	}
	merged, err := s.github.mergePull(ctx, token, repository, number, expected, head)
	if err != nil {
		return PullMerge{}, publicError(err)
	}
	return merged, nil
}

func (c *gitHubClient) mergePull(ctx context.Context, token, repository string, number uint64, expected PullRequest, head string) (PullMerge, error) {
	if number == 0 || !pullCommit.MatchString(head) {
		return PullMerge{}, errGitHubReply
	}
	path := "/repos/" + repository + "/pulls/" + strconv.FormatUint(number, 10)
	var pull githubPull
	if err := c.get(ctx, token, path, nil, maxUserBytes, &pull); err != nil {
		if errors.Is(err, errRefused) || hasGitHubStatus(err, http.StatusNotFound) {
			return PullMerge{Refusal: "GitHub would not grant access to the pull request."}, nil
		}
		return PullMerge{}, err
	}
	if pull.Number != number || !pull.matches(repository, expected) {
		return PullMerge{Refusal: "The pull request branches changed on GitHub."}, nil
	}
	if pull.Head.SHA != head {
		return PullMerge{Refusal: "The pull request head changed on GitHub. Refresh the review before approving again."}, nil
	}
	if pull.Merged {
		if !pullCommit.MatchString(pull.Commit) {
			return PullMerge{}, errGitHubReply
		}
		return PullMerge{Commit: pull.Commit}, nil
	}
	if expected.ExpectedBase != "" && pull.Base.SHA != expected.ExpectedBase {
		return PullMerge{Refusal: "The GitHub base changed after import verification. Check the pull request against the new base before merging."}, nil
	}
	if pull.State != "open" {
		return PullMerge{Refusal: "The pull request is closed on GitHub.", State: "CLOSED"}, nil
	}
	body, err := json.Marshal(map[string]string{"sha": head, "merge_method": "merge"})
	if err != nil {
		return PullMerge{}, err
	}
	var result struct {
		Merged bool   `json:"merged"`
		Commit string `json:"sha"`
	}
	err = c.do(ctx, http.MethodPut, token, path+"/merge", "application/json", bytes.NewReader(body), maxUserBytes, &result)
	switch {
	case hasGitHubStatus(err, http.StatusConflict):
		return PullMerge{Refusal: "The pull request head changed on GitHub. Refresh the review before approving again."}, nil
	case hasGitHubStatus(err, http.StatusMethodNotAllowed, http.StatusUnprocessableEntity):
		return PullMerge{Refusal: "GitHub cannot merge this pull request. Check for conflicts or required checks."}, nil
	case errors.Is(err, errRefused), hasGitHubStatus(err, http.StatusNotFound):
		return PullMerge{Refusal: "GitHub denied permission to merge this pull request."}, nil
	case err != nil:
		return PullMerge{}, err
	case !result.Merged:
		return PullMerge{Refusal: "GitHub refused to merge this pull request."}, nil
	case !pullCommit.MatchString(result.Commit):
		return PullMerge{}, fmt.Errorf("%w: merge commit missing", errGitHubReply)
	default:
		return PullMerge{Commit: result.Commit}, nil
	}
}
