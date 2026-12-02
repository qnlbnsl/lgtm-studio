package projects

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxCloneLinkBytes is the limit of a clone link in the contract.
const maxCloneLinkBytes = 2048

var (
	errTrackRepositoryMissing = store.NewDomainError("The repository was not found.")
	errTrackNotTracked        = store.NewDomainError("The repository is not tracked.")
	errTrackHasFolder         = store.NewDomainError("The repository has a folder or a project.")
	errTrackSettingUp         = store.NewDomainError("The repository is being set up.")
)

// trackedLink is a link that the owner pasted, read under the rules of tracking.
type trackedLink struct {
	// clone is the link as the owner pasted it, with its user name. A clone uses it.
	clone string
	// origin is the credential-free comparison form, which the repository stores as its remote.
	origin string
	// name is the last part of the link without .git, under the rules of a repository's folder name.
	name string
}

// parseTrackedLink reads an HTTPS or SSH link to a repository. A link with a password, another
// scheme, or a last part that cannot name a folder is refused. A user name is kept in the clone
// link and left out of the comparison form. The short SSH form `user@host:path` compares equal
// to `ssh://host/path`, as a hosting service treats both forms as one repository.
func parseTrackedLink(raw string) (trackedLink, bool) {
	if raw == "" || len(raw) > maxCloneLinkBytes || !utf8.ValidString(raw) ||
		strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return trackedLink{}, false
	}
	var scheme, authority, linkPath string
	if before, rest, network := strings.Cut(raw, "://"); network {
		scheme = strings.ToLower(before)
		if scheme != "https" && scheme != "ssh" {
			return trackedLink{}, false
		}
		authority, linkPath, _ = strings.Cut(rest, "/")
	} else {
		// The short form has no scheme. Its host ends at the first colon, so a password, which
		// would put a colon before the at sign, leaves an at sign in the path and is refused there.
		scheme = "ssh"
		var found bool
		authority, linkPath, found = strings.Cut(raw, ":")
		linkPath = strings.TrimPrefix(linkPath, "/")
		if !found || strings.Contains(linkPath, "@") {
			return trackedLink{}, false
		}
	}
	host := authority
	if user, rest, hasUser := strings.Cut(authority, "@"); hasUser {
		if user == "" || strings.ContainsAny(user, ":@/[]") {
			return trackedLink{}, false
		}
		host = rest
	}
	// A single-letter host is ambiguous with a local drive path.
	if len(host) <= 1 || linkPath == "" {
		return trackedLink{}, false
	}
	origin, valid := normalizeOrigin(scheme + "://" + host + "/" + linkPath)
	if !valid {
		return trackedLink{}, false
	}
	last := strings.TrimSuffix(linkPath, "/")
	last = last[strings.LastIndexByte(last, '/')+1:]
	name := strings.TrimSuffix(last, ".git")
	if !validRepositoryCreationName(name) {
		return trackedLink{}, false
	}
	return trackedLink{clone: raw, origin: origin, name: name}, true
}

// TrackRepository tracks a repository by its link in one keyed write. A stored repository with an
// equal remote is marked tracked and returned. Otherwise a new repository without a folder is stored.
func (s *Service) TrackRepository(ctx context.Context, req *connect.Request[webv1.TrackRepositoryRequest]) (*connect.Response[webv1.TrackRepositoryResponse], error) {
	link, ok := parseTrackedLink(req.Msg.GetLink())
	if !ok {
		return nil, projectError(connect.CodeInvalidArgument, "The link is not an HTTPS or SSH link to a repository.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceTrackRepositoryProcedure, link.clone)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			repository, err := trackRepository(ctx, tx, link)
			if err != nil {
				return nil, err
			}
			return proto.Marshal(&webv1.TrackRepositoryResponse{Repository: repository})
		})
	if err != nil {
		return nil, folderOperationError(err)
	}
	var response webv1.TrackRepositoryResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

func trackRepository(ctx context.Context, tx *store.Tx, link trackedLink) (*webv1.Repository, error) {
	// Two tracks of one link wait for each other, so that they store one repository.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-track:' || $1, 0))", link.origin); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT id, remote FROM repositories WHERE remote IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	var id string
	for rows.Next() {
		var candidate, remote string
		if err := rows.Scan(&candidate, &remote); err != nil {
			rows.Close()
			return nil, err
		}
		if origin, valid := normalizeOrigin(remote); valid && origin == link.origin && id == "" {
			id = candidate
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if id == "" {
		if id, err = store.NewID(); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote, remote_omitted, tracked, clone_link)
VALUES ($1, $2, '', $3, false, true, $4)`, id, link.name, link.origin, link.clone)
	} else {
		_, err = tx.Exec(ctx, "UPDATE repositories SET tracked = true, clone_link = $2 WHERE id = $1", id, link.clone)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Record(store.ChangeRef{Topic: "repositories", Key: id, Change: store.Saved}); err != nil {
		return nil, err
	}
	repository, found, err := loadRepository(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errInvalidFolderReply
	}
	return repository, nil
}

// UntrackRepository removes a tracked repository that has no folder, no project and no running
// set-up, in one keyed write.
func (s *Service) UntrackRepository(ctx context.Context, req *connect.Request[webv1.UntrackRepositoryRequest]) (*connect.Response[webv1.UntrackRepositoryResponse], error) {
	id := req.Msg.GetRepositoryId()
	if !projectID.MatchString(id) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceUntrackRepositoryProcedure, id)
	if err != nil {
		return nil, err
	}
	_, err = s.store.WriteOnce(ctx, receipt,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return []byte{}, untrackRepository(ctx, tx, id)
		})
	if err != nil {
		return nil, trackError(err)
	}
	return connect.NewResponse(&webv1.UntrackRepositoryResponse{}), nil
}

func untrackRepository(ctx context.Context, tx *store.Tx, id string) error {
	var tracked, used bool
	var setupState *string
	err := tx.QueryRow(ctx, `
SELECT r.tracked,
       EXISTS (SELECT FROM repository_folders f WHERE f.repository_id = r.id)
           OR EXISTS (SELECT FROM projects p WHERE p.repository_id = r.id),
       (SELECT s.state FROM repository_setups s WHERE s.repository_id = r.id)
FROM repositories r WHERE r.id = $1
FOR UPDATE OF r`, id).Scan(&tracked, &used, &setupState)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errTrackRepositoryMissing
	case err != nil:
		return err
	case !tracked:
		return errTrackNotTracked
	case used:
		return errTrackHasFolder
	case setupState != nil && *setupState == setupStateCloning:
		return errTrackSettingUp
	}
	// The set-up row goes with the repository.
	if _, err := tx.Exec(ctx, "DELETE FROM repositories WHERE id = $1", id); err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "repositories", Key: id, Change: store.Removed})
}

// trackError maps the refusals of tracking, untracking and set-up to their codes.
func trackError(err error) error {
	switch {
	case errors.Is(err, errTrackRepositoryMissing):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errTrackNotTracked), errors.Is(err, errTrackHasFolder), errors.Is(err, errTrackSettingUp),
		errors.Is(err, errRepositoryRootUnusable), errors.Is(err, errProjectHarnessUnsupported),
		errors.Is(err, errRepositoryNameReserved):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errSetupFolderOnMachine), errors.Is(err, errProjectRepositoryHasAgent):
		return connect.NewError(connect.CodeAlreadyExists, err)
	default:
		return folderOperationError(err)
	}
}
