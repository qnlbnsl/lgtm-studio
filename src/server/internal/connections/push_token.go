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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// HandOutPushToken serves credentials only for a checkout of the authenticated machine.
func (s *Service) HandOutPushToken(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error) {
	return s.HandOutPushTokenForBranch(ctx, tx, machineID, req, "", "")
}

// HandOutPushTokenForBranch resolves a project override for a branch in the active push command.
// A folder-only call uses the repository project's choice. The command identifier binds the
// installation to its push so a later refusal is independent of settings changes.
func (s *Service) HandOutPushTokenForBranch(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetPushTokenRequest, commandID, branch string) (*linkv1.GetPushTokenResponse, error) {
	return s.handOutGitCredential(ctx, tx, machineID, req, commandID, branch, "")
}

// HandOutMergeSyncToken resolves credentials for the repository named by the active sync.
func (s *Service) HandOutMergeSyncToken(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetPushTokenRequest, branch, repository string) (*linkv1.GetPushTokenResponse, error) {
	return s.handOutGitCredential(ctx, tx, machineID, req, "", branch, repository)
}

// HandOutCheckoutGitCredential uses the exact project of an authorized checkout operation.
func (s *Service) HandOutCheckoutGitCredential(ctx context.Context, tx *store.Tx, projectID, commandID string) (*linkv1.GetPushTokenResponse, error) {
	choice, err := settings.Git(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	if choice.Repository != "" {
		reply, ok, err := s.signInCredential(ctx, tx, choice.Repository)
		if err != nil {
			return nil, s.credentialError(err)
		}
		if ok {
			return reply, nil
		}
	}
	if choice.Repository == "" || choice.Identity == nil ||
		choice.Mode != webv1.GithubMode_GITHUB_MODE_TOKEN && choice.Mode != webv1.GithubMode_GITHUB_MODE_APP {
		return &linkv1.GetPushTokenResponse{MachineCredentials: true, PushPath: linkv1.PushPath_PUSH_PATH_GIT}, nil
	}
	return s.pushCredentials(ctx, tx, choice, commandID)
}

func (s *Service) handOutGitCredential(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetPushTokenRequest, commandID, branch, repository string) (*linkv1.GetPushTokenResponse, error) {
	var projectID, remote string
	err := tx.QueryRow(ctx, `
SELECT coalesce((
    SELECT p.id FROM projects p
    WHERE p.repository_id = f.repository_id AND NOT p.archived AND NOT p.deleted
      AND p.kind = 'repository'
    ORDER BY (p.folder_id = f.id AND p.machine_id = f.machine_id) DESC, p.id
    LIMIT 1
), ''), coalesce(r.remote, '')
FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
WHERE f.id = $1 AND f.machine_id = $2`, req.GetFolderId(), machineID).Scan(&projectID, &remote)
	if isNoRows(err) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("The request does not name a repository folder of this machine."))
	}
	if err != nil {
		return nil, err
	}
	if branch != "" {
		err := tx.QueryRow(ctx, `
SELECT p.id FROM projects p
JOIN repository_folders f ON f.repository_id = p.repository_id
WHERE f.id = $1 AND NOT p.archived AND NOT p.deleted AND (
    p.branch = $2 OR EXISTS (
        SELECT 1 FROM agents a WHERE a.project_id = p.id AND a.machine_id = f.machine_id AND a.branch = $2))
ORDER BY (p.branch = $2) DESC NULLS LAST, p.id LIMIT 1`, req.GetFolderId(), branch).Scan(&projectID)
		if err != nil && !isNoRows(err) {
			return nil, err
		}
	}
	choice, err := settings.Git(ctx, tx, projectID, remote)
	if err != nil {
		return nil, err
	}
	if repository != "" && !strings.EqualFold(repository, choice.Repository) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("The repository remote changed after the merge."))
	}
	return s.pushCredentials(ctx, tx, choice, commandID)
}

func (s *Service) pushCredentials(ctx context.Context, tx *store.Tx, choice settings.GitChoice, commandID string) (*linkv1.GetPushTokenResponse, error) {
	// The person's GitHub sign-in answers first for a repository that it covers, as the owner
	// decided on 2026-12-07.
	if choice.Repository != "" {
		reply, ok, err := s.signInCredential(ctx, tx, choice.Repository)
		if err != nil {
			return nil, s.credentialError(err)
		}
		if ok {
			return reply, nil
		}
	}
	reply := &linkv1.GetPushTokenResponse{
		PushPath: linkv1.PushPath_PUSH_PATH_GIT, Repository: choice.Repository, Identity: choice.Identity,
	}
	var credential pushCredential
	var err error
	switch {
	case choice.Repository == "" || choice.Mode != webv1.GithubMode_GITHUB_MODE_TOKEN && choice.Mode != webv1.GithubMode_GITHUB_MODE_APP:
		// A repository that the sign-in does not cover uses the machine's own credentials in the
		// sign-in mode.
		reply.MachineCredentials = true
	case choice.Mode == webv1.GithubMode_GITHUB_MODE_TOKEN:
		credential, err = s.personalCredential(ctx, tx, choice.AccountKey)
	case choice.Mode == webv1.GithubMode_GITHUB_MODE_APP:
		credential, err = s.appCredential(ctx, tx, choice)
		if choice.As == webv1.GithubAs_GITHUB_AS_BOT {
			reply.PushPath = linkv1.PushPath_PUSH_PATH_GITHUB_API
		}
	}
	if err != nil {
		var refusal *pushRefusal
		if errors.As(err, &refusal) {
			return nil, refusal
		}
		if rate := s.rateLimitError(err); rate != nil {
			return nil, rate
		}
		return nil, publicError(err)
	}
	if commandID != "" {
		if _, err := tx.Exec(ctx, `UPDATE link_commands SET push_installation_id = $2 WHERE id = $1`,
			commandID, credential.installationID); err != nil {
			return nil, err
		}
	}
	if !reply.MachineCredentials {
		reply.ApiBase = s.github.base
		reply.Token = credential.token
		reply.ExpiresAt = timestamppb.New(credential.expiresAt)
	}
	return reply, nil
}

func (s *Service) personalCredential(ctx context.Context, tx *store.Tx, key string) (pushCredential, error) {
	if key == "" {
		return pushCredential{}, connect.NewError(connect.CodeFailedPrecondition, errNoAccount)
	}
	var loginKey string
	err := tx.QueryRow(ctx, `
SELECT login_key FROM github_accounts WHERE login_key = $1 AND via = 'token' AND NOT refused FOR SHARE`, key).Scan(&loginKey)
	if isNoRows(err) {
		return pushCredential{}, connect.NewError(connect.CodeFailedPrecondition, errNoAccount)
	}
	if err != nil {
		return pushCredential{}, err
	}
	token, found, err := s.secrets.ReadSecret(ctx, secretName(loginKey))
	defer clear(token)
	if err != nil {
		return pushCredential{}, errVault
	}
	credential := string(token)
	if !found || !validToken(credential) {
		return pushCredential{}, connect.NewError(connect.CodeFailedPrecondition, errAccountRefused)
	}
	return pushCredential{token: credential, expiresAt: s.now().Add(time.Hour)}, nil
}

func (s *Service) appCredential(ctx context.Context, tx *store.Tx, choice settings.GitChoice) (pushCredential, error) {
	owner, repository, _ := strings.Cut(choice.Repository, "/")
	app, err := scanApp(tx.QueryRow(ctx, appSelect+` WHERE g.login_key = $1 AND g.installation_id IS NOT NULL FOR UPDATE OF a, g`, choice.AccountKey))
	if isNoRows(err) {
		return pushCredential{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("The GitHub App of %s is not connected.", owner))
	}
	if err != nil {
		return pushCredential{}, err
	}
	appRefused := fmt.Sprintf("GitHub refused the App of %s.", app.login)
	if app.refused {
		return pushCredential{}, connect.NewError(connect.CodeFailedPrecondition, errors.New(appRefused))
	}

	var credential pushCredential
	if choice.As == webv1.GithubAs_GITHUB_AS_OWNER {
		credential, err = s.ownerCredential(ctx, tx, app, choice.Repository)
	} else {
		credential, err = s.installationCredential(ctx, app, repository)
		credential.installationID = &app.installationID
	}
	switch {
	case err == nil:
		return credential, nil
	case errors.Is(err, errRepoOutsideInstallation):
		return pushCredential{}, connect.NewError(connect.CodePermissionDenied,
			fmt.Errorf("The App of %s cannot reach %s.", app.login, repository))
	case errors.Is(err, errOwnerAuthorization):
		sentence := fmt.Sprintf("The owner's authorization of %s ended.", app.login)
		if !app.ownerAuthorized {
			return pushCredential{}, connect.NewError(connect.CodeFailedPrecondition, errors.New(sentence))
		}
		if err := s.secrets.DeleteSecret(ctx, ownerSecretName(app.id)); err != nil {
			return pushCredential{}, errVault
		}
		if _, err := tx.Exec(ctx, `UPDATE github_apps SET owner_authorized = false WHERE app_id = $1`, app.id); err != nil {
			return pushCredential{}, err
		}
		if err := s.recordPushFailure(ctx, tx, sentence); err != nil {
			return pushCredential{}, err
		}
		return pushCredential{}, &pushRefusal{errors.New(sentence)}
	case choice.As != webv1.GithubAs_GITHUB_AS_OWNER && hasGitHubStatus(err, http.StatusUnauthorized, http.StatusNotFound):
		if err := s.refuseInstallation(ctx, tx, app); err != nil {
			return pushCredential{}, err
		}
		return pushCredential{}, &pushRefusal{errors.New(appRefused)}
	default:
		return pushCredential{}, err
	}
}

// RefusePushInstallation handles a client publication refusal for the installation issued to it.
// Removal, replacement and another refusal can happen while the push is running.
func (s *Service) RefusePushInstallation(ctx context.Context, tx *store.Tx, id int64) error {
	app, err := scanApp(tx.QueryRow(ctx, appSelect+` WHERE g.installation_id = $1 FOR UPDATE OF a, g`, id))
	if isNoRows(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if app.refused {
		return nil
	}
	return s.refuseInstallation(ctx, tx, app)
}

func (s *Service) refuseInstallation(ctx context.Context, tx *store.Tx, app gitHubApp) error {
	s.forgetInstallation(app.installationID)
	if err := markAppRefused(ctx, tx, app); err != nil {
		return err
	}
	return s.recordPushFailure(ctx, tx, fmt.Sprintf("GitHub refused the App of %s.", app.login))
}

// pushRefusal asks the Link handler to commit the account change before returning the refusal.
type pushRefusal struct{ error }

func (e *pushRefusal) CommitRefusal() *connect.Error {
	return connect.NewError(connect.CodeFailedPrecondition, e.error)
}

func (s *Service) recordPushFailure(ctx context.Context, tx *store.Tx, sentence string) error {
	if s.notifyPushFailure != nil {
		return s.notifyPushFailure(ctx, tx, sentence)
	}
	return nil
}
