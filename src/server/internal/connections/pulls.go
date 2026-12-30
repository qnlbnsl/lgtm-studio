package connections

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// PullRequest describes the pull request to open after the client has pushed its head.
type PullRequest struct {
	// ExpectedBase is a local precondition for verified imports, never a request field.
	ExpectedBase string `json:"-"`
	Title        string `json:"title"`
	Head         string `json:"head"`
	Base         string `json:"base"`
	Body         string `json:"body,omitempty"`
}

// OpenPullRequest uses the repository's current GitHub identity and keeps the credential on
// the server. A caller runs this after the branch push succeeds.
func (s *Service) OpenPullRequest(ctx context.Context, projectID, remote string, pull PullRequest) (string, error) {
	if strings.TrimSpace(pull.Title) == "" || pull.Head == "" || pull.Base == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, errors.New("A pull request requires a title, a head and a base."))
	}
	credential, repository, err := s.pullCredentials(ctx, projectID, remote)
	if err != nil {
		return "", err
	}
	var reply struct {
		URL string `json:"html_url"`
	}
	if err := s.openPullRequest(ctx, credential, repository, pull, &reply); err != nil {
		return "", err
	}
	if reply.URL == "" {
		return "", publicError(errGitHubReply)
	}
	return reply.URL, nil
}

func (s *Service) openPullRequest(ctx context.Context, credential, repository string, pull PullRequest, reply any) error {
	if err := s.github.post(ctx, credential, "/repos/"+repository+"/pulls", pull, reply); err != nil {
		if rate := s.rateLimitError(err); rate != nil {
			return rate
		}
		switch {
		case hasGitHubStatus(err, http.StatusForbidden, http.StatusNotFound):
			return connect.NewError(connect.CodePermissionDenied, errors.New("GitHub denied permission to open a pull request in "+repository+"."))
		case hasGitHubStatus(err, http.StatusUnprocessableEntity):
			return connect.NewError(connect.CodeFailedPrecondition, errors.New("GitHub refused to open the pull request."))
		}
		return publicError(err)
	}
	return nil
}

func (s *Service) pullCredentials(ctx context.Context, projectID, remote string) (credential, repository string, err error) {
	var refusal error
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		choice, err := settings.Git(ctx, tx, projectID, remote)
		if err != nil {
			return err
		}
		reply, err := s.pushCredentials(ctx, tx, choice, "")
		var changed *pushRefusal
		if errors.As(err, &changed) {
			refusal = changed.CommitRefusal()
			return nil
		}
		if err != nil {
			refusal = err
			return err
		}
		if reply.GetMachineCredentials() {
			refusal = connect.NewError(connect.CodeFailedPrecondition,
				errors.New("A pull request requires a connected GitHub account."))
			return refusal
		}
		credential, repository = reply.GetToken(), reply.GetRepository()
		return nil
	})
	if err != nil {
		if refusal != nil && connect.CodeOf(refusal) != connect.CodeUnknown {
			return "", "", refusal
		}
		return "", "", publicError(err)
	}
	if refusal != nil {
		return "", "", refusal
	}
	return credential, repository, nil
}
