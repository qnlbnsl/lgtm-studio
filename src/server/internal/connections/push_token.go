package connections

import (
	"context"
	"errors"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// HandOutPushToken serves the credentials of a main checkout on the authenticated machine.
// The repository project's settings apply when it has one. The secret goes from the vault to
// the reply in memory, outside the command queue and the receipt store.
func (s *Service) HandOutPushToken(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error) {
	var projectID string
	err := tx.QueryRow(ctx, `
SELECT coalesce(p.id, '')
FROM repository_folders f
LEFT JOIN projects p ON p.repository_id = f.repository_id AND p.kind = 'repository' AND NOT p.archived AND NOT p.deleted
WHERE f.id = $1 AND f.machine_id = $2`, req.GetFolderId(), machineID).Scan(&projectID)
	if isNoRows(err) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("The request does not name a repository folder of this machine."))
	}
	if err != nil {
		return nil, err
	}
	choice, err := settings.Git(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	if choice.As == webv1.GithubAs_GITHUB_AS_BOT {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("This server cannot create the GitHub App bot yet."))
	}
	if choice.Identity == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoAccount)
	}

	// Hold the account row while reading its token. A reconnect or disconnect changes the row
	// under a lock before writing or deleting the secret.
	var loginKey string
	err = tx.QueryRow(ctx, `
SELECT login_key FROM github_accounts WHERE login_key = $1 AND NOT refused FOR SHARE`,
		strings.ToLower(choice.Identity.GetName())).Scan(&loginKey)
	if isNoRows(err) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoAccount)
	}
	if err != nil {
		return nil, err
	}
	token, found, err := s.secrets.ReadSecret(ctx, secretName(loginKey))
	defer clear(token)
	if err != nil {
		return nil, publicError(errVault)
	}
	credential := string(token)
	if !found || !validToken(credential) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errAccountRefused)
	}
	// The deadline bounds client use of this delivery. GitHub controls the owner's token lifetime.
	return &linkv1.GetPushTokenResponse{
		Token: credential, Identity: choice.Identity, ExpiresAt: timestamppb.New(time.Now().Add(time.Hour)),
	}, nil
}
