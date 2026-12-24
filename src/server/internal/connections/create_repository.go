package connections

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type createdRepository struct {
	ID          int64  `json:"id"`
	Name        string `json:"full_name"`
	Private     bool   `json:"private"`
	Description string `json:"description"`
	Permissions struct {
		Push bool `json:"push"`
	} `json:"permissions"`
}

// Select the connected account explicitly. Never fall back to the runner's
// credentials or a different login when the selected authority is unavailable.
func (s *Service) creationCredential(ctx context.Context, tx *store.Tx, login string) (pushCredential, error) {
	key := strings.ToLower(login)
	mode, err := readMode(ctx, tx)
	if err != nil {
		return pushCredential{}, err
	}
	switch mode {
	case webv1.GithubMode_GITHUB_MODE_TOKEN:
		return s.personalCredential(ctx, tx, key)
	case webv1.GithubMode_GITHUB_MODE_APP:
		app, err := scanApp(tx.QueryRow(ctx, appSelect+" WHERE g.login_key = $1 AND g.installation_id IS NOT NULL FOR UPDATE OF a, g", key))
		if err != nil || app.refused || !app.allRepositories || !app.ownerAuthorized {
			return pushCredential{}, errNoAccount
		}
		return s.ownerCredential(ctx, tx, app, "")
	case webv1.GithubMode_GITHUB_MODE_SIGN_IN:
		in, ok, err := readSignIn(ctx, tx)
		if err != nil || !ok || in.refused {
			return pushCredential{}, errNoAccount
		}
		if key != in.loginKey {
			var installed bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM github_sign_in_installations WHERE login_key=$1 AND account_key=$2)", in.loginKey, key).Scan(&installed); err != nil || !installed {
				return pushCredential{}, errNoAccount
			}
		}
		tokens, err := s.signInToken(ctx, in.loginKey)
		if err != nil {
			return pushCredential{}, err
		}
		return pushCredential{token: tokens.Token, expiresAt: s.now().Add(30 * time.Minute)}, nil
	}
	return pushCredential{}, errNoAccount
}

func remoteConflict(slug string) error {
	return connect.NewError(connect.CodeAlreadyExists, fmt.Errorf("GitHub repository %s already exists or has changed.", slug))
}

// EnsureRepository compares the immutable GitHub ID on every resume. Before the
// first reply is durable, the server-generated operation in the description
// distinguishes a lost POST response from a pre-existing repository.
func (s *Service) EnsureRepository(ctx context.Context, setup *webv1.RepositoryCreation, name, operation string, known int64, beforePost func() error) (int64, error) {
	var credential pushCredential
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		credential, err = s.creationCredential(ctx, tx, setup.Account)
		return err
	})
	if err != nil {
		return 0, creationError(err)
	}
	slug := setup.Owner + "/" + name
	marker := "Created by LGTM Studio · " + operation
	var repo createdRepository
	err = s.github.get(ctx, credential.token, "/repos/"+slug, nil, maxUserBytes, &repo)
	if hasGitHubStatus(err, http.StatusNotFound) {
		if known != 0 {
			return 0, remoteConflict(slug)
		}
		if beforePost == nil {
			return 0, nil
		}
		if !setup.CreateRemote {
			return 0, connect.NewError(connect.CodePermissionDenied, errNoAccount)
		}
		user, err := s.github.user(ctx, credential.token, "/user")
		if err != nil {
			return 0, creationError(err)
		}
		path := "/user/repos"
		if !strings.EqualFold(user.Login, setup.Owner) {
			path = "/orgs/" + setup.Owner + "/repos"
		}
		if err := beforePost(); err != nil {
			return 0, err
		}
		err = s.github.post(ctx, credential.token, path, map[string]any{"name": name, "private": !setup.Public, "auto_init": false, "description": marker}, &repo)
		if hasGitHubStatus(err, http.StatusConflict, http.StatusUnprocessableEntity) {
			// A concurrent request can have won, including a retry of ours.
			err = s.github.get(ctx, credential.token, "/repos/"+slug, nil, maxUserBytes, &repo)
			if hasGitHubStatus(err, http.StatusNotFound) {
				return 0, connect.NewError(connect.CodeFailedPrecondition, errors.New("GitHub rejected the repository settings. Check the name and the organization’s rules."))
			}
		}
		if err != nil {
			return 0, creationError(err)
		}
	} else if err != nil {
		return 0, creationError(err)
	}
	if repo.ID <= 0 || !strings.EqualFold(repo.Name, slug) || repo.Private == setup.Public ||
		known != 0 && repo.ID != known || known == 0 && repo.Description != marker {
		return 0, remoteConflict(slug)
	}
	return repo.ID, nil
}

// CreationToken runs only for a dispatched, authorized initial push. Check
// visibility, identity and write access again immediately before lending a token.
func (s *Service) CreationToken(ctx context.Context, tx *store.Tx, setup *webv1.RepositoryCreation, name string, id int64) (*linkv1.GetPushTokenResponse, error) {
	denied := connect.NewError(connect.CodePermissionDenied, errors.New("Publication is not authorized."))
	if !setup.Publish || !setup.CreateRemote || id <= 0 {
		return nil, denied
	}
	cred, err := s.creationCredential(ctx, tx, setup.Account)
	if err != nil {
		return nil, denied
	}
	slug := setup.Owner + "/" + name
	var repo createdRepository
	if s.github.get(ctx, cred.token, "/repos/"+slug, nil, maxUserBytes, &repo) != nil || !repo.Permissions.Push ||
		!strings.EqualFold(repo.Name, slug) || repo.ID != id || repo.Private == setup.Public {
		return nil, denied
	}
	return &linkv1.GetPushTokenResponse{Token: cred.token, Repository: slug, ApiBase: s.github.base, ExpiresAt: timestamppb.New(cred.expiresAt), PushPath: linkv1.PushPath_PUSH_PATH_GIT}, nil
}

func creationError(err error) error {
	if hasGitHubStatus(err, http.StatusForbidden) && errors.Is(err, errRefused) {
		return connect.NewError(connect.CodePermissionDenied, errors.New("This GitHub account lacks permission to create a repository for the selected owner."))
	}
	return publicError(err)
}

// ClearCreationMarker removes only our own temporary description after the
// numeric ID is durable. A user edit always takes precedence.
func (s *Service) ClearCreationMarker(ctx context.Context, setup *webv1.RepositoryCreation, name, operation string, id int64) {
	var credential pushCredential
	if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		credential, err = s.creationCredential(ctx, tx, setup.Account)
		return err
	}); err != nil {
		return
	}
	slug := setup.Owner + "/" + name
	var repo createdRepository
	path := "/repos/" + slug
	if s.github.get(ctx, credential.token, path, nil, maxUserBytes, &repo) != nil || repo.ID != id || !strings.EqualFold(repo.Name, slug) || repo.Description != "Created by LGTM Studio · "+operation {
		return
	}
	_ = s.github.do(ctx, http.MethodPatch, credential.token, path, "application/json", strings.NewReader(`{"description":""}`), 0, nil)
}
