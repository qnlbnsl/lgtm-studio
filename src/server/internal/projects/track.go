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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// maxCloneLinkBytes is the limit of a clone link in the contract.
const maxCloneLinkBytes = 2048

var (
	errTrackRepositoryMissing = store.NewDomainError("The repository was not found.")
	errTrackNotTracked        = store.NewDomainError("The repository is not tracked.")
	errTrackHasProject        = store.NewDomainError("The repository has a project that is not archived.")
	errTrackSettingUp         = store.NewDomainError("The repository is being set up.")
	// errTrackAgentChanged refuses a removal during which another agent of the repository started.
	// Its machine was not locked before the repository, so this write cannot stop it.
	errTrackAgentChanged = store.NewDomainError("The repository's agent changed during the removal.")
	// The refusals of a removal while something of the repository runs on a machine.
	errTrackPreviewRuns   = store.NewDomainError("A preview of the repository has not stopped.")
	errTrackTerminalOpen  = store.NewDomainError("A terminal of the repository has not ended.")
	errTrackActionRunOpen = store.NewDomainError("An action run of the repository has not ended.")
	errTrackTestRunOpen   = store.NewDomainError("A test run of the repository has not ended.")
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
	// A removed repository is not found again: its link is stored as a new repository.
	rows, err := tx.Query(ctx, "SELECT id, remote FROM repositories WHERE remote IS NOT NULL AND NOT removed ORDER BY id")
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

// UntrackRepository removes a repository and detaches its folders in one keyed write. A tracked
// repository's own agents are stopped by removal. The agents of a local repository must have
// stopped before removal. The files stay on their machines in either case.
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
			return []byte{}, s.untrackRepository(ctx, tx, id)
		})
	if err != nil {
		return nil, trackError(err)
	}
	return connect.NewResponse(&webv1.UntrackRepositoryResponse{}), nil
}

// repositoryOwnProject returns the repository's own project that is not archived, or "".
func repositoryOwnProject(ctx context.Context, tx *store.Tx, repositoryID string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `
SELECT id FROM projects WHERE repository_id = $1 AND kind = 'repository' AND NOT archived`, repositoryID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

func (s *Service) untrackRepository(ctx context.Context, tx *store.Tx, id string) error {
	var tracked, attachedOrHasProjects bool
	err := tx.QueryRow(ctx, `
SELECT tracked,
       EXISTS (SELECT FROM repository_folders WHERE repository_id = $1)
       OR EXISTS (SELECT FROM projects WHERE repository_id = $1)
FROM repositories WHERE id = $1 AND NOT removed`, id).Scan(&tracked, &attachedOrHasProjects)
	if errors.Is(err, pgx.ErrNoRows) {
		return errTrackRepositoryMissing
	}
	if err != nil {
		return err
	}
	if !tracked {
		if !attachedOrHasProjects {
			return errTrackNotTracked
		}
		return s.removeLocalRepository(ctx, tx, id)
	}
	return s.removeTrackedRepository(ctx, tx, id)
}

func (s *Service) removeTrackedRepository(ctx context.Context, tx *store.Tx, id string) error {
	// The stop locks the machines of the agents. A machine is locked before a repository, as in
	// machine removal and in a set-up, so the agents stop before the repository is locked. A
	// refusal below undoes the stop with the write.
	ownProject, err := repositoryOwnProject(ctx, tx, id)
	if err != nil {
		return err
	}
	if ownProject != "" && s.agents != nil {
		if err := s.agents.StopProjectAgents(ctx, tx, ownProject); err != nil {
			return err
		}
	}
	var tracked bool
	err = tx.QueryRow(ctx, `
SELECT tracked FROM repositories WHERE id = $1 AND NOT removed FOR UPDATE`, id).Scan(&tracked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errTrackRepositoryMissing
	case err != nil:
		return err
	case !tracked:
		return errTrackNotTracked
	}
	// Read after taking the lock, so a project, a set-up or an agent committed while this write
	// waited is visible. An archived or a deleted project does not keep the repository.
	var used, cloning bool
	var running string
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM projects WHERE repository_id = $1
           AND kind IS DISTINCT FROM 'repository' AND NOT archived AND NOT deleted),
       EXISTS (SELECT FROM repository_setups WHERE repository_id = $1 AND state = 'cloning'),
       `+repositoryRunning, id).Scan(&used, &cloning, &running); err != nil {
		return err
	}
	current, err := repositoryOwnProject(ctx, tx, id)
	if err != nil {
		return err
	}
	switch {
	case used:
		return errTrackHasProject
	case cloning:
		return errTrackSettingUp
	case current != ownProject:
		return errTrackAgentChanged
	}
	if refusal, runs := repositoryRunningRefusals[running]; runs {
		return refusal
	}
	if ownProject != "" {
		// An archived project's agents are never resumed. The agents watch publishes that.
		if _, err := tx.Exec(ctx, "UPDATE projects SET archived = true WHERE id = $1", ownProject); err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: ownProject, Change: store.Saved}); err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: agentsRefreshKey, Change: store.Saved}); err != nil {
			return err
		}
	}
	// Only the records of the folders go. The server sends no command about the checkouts.
	if _, err := tx.Exec(ctx, "DELETE FROM repository_folders WHERE repository_id = $1", id); err != nil {
		return err
	}
	return forgetRepository(ctx, tx, id)
}

// forgetRepository hides the repository or deletes it when it has no projects to keep.
func forgetRepository(ctx context.Context, tx *store.Tx, id string) error {
	var named bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM projects WHERE repository_id = $1)", id).Scan(&named); err != nil {
		return err
	}
	if err := leaveWorkspaces(ctx, tx, []string{id}); err != nil {
		return err
	}
	var err error
	if named {
		// Archived and deleted projects still name the repository, so its row stays, out of every
		// list, and those projects stay readable. A failed set-up has no repository to show it.
		if _, err := tx.Exec(ctx, "DELETE FROM repository_setups WHERE repository_id = $1", id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE repositories SET removed = true WHERE id = $1", id); err != nil {
			return err
		}
		// Both removal paths change the repository name delivered by the projects watch.
		err = tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectsRefreshKey, Change: store.Saved})
	} else {
		// The set-up row goes with the repository.
		_, err = tx.Exec(ctx, "DELETE FROM repositories WHERE id = $1", id)
	}
	if err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{Topic: "repositories", Key: id, Change: store.Removed})
}

// repositoryRunning selects what of a repository has not ended on a machine: "preview",
// "terminal", "action_run", "test_run" or "". It covers the repository's main checkouts and its
// projects. The terminal of an interactive agent ends with its agent, so it does not count.
const repositoryRunning = `CASE
    WHEN EXISTS (SELECT FROM previews v WHERE v.state IN ('starting', 'running') AND (v.repository_id = $1
        OR v.project_id IN (SELECT id FROM projects WHERE repository_id = $1))) THEN 'preview'
    WHEN EXISTS (SELECT FROM terminals t WHERE t.state <> 'ended' AND t.agent_id IS NULL AND (
        (t.place_kind = 'repository' AND t.place_id = $1)
        OR (t.place_kind = 'project' AND t.place_id IN (SELECT id FROM projects WHERE repository_id = $1)))) THEN 'terminal'
    WHEN EXISTS (SELECT FROM action_runs WHERE repository_id = $1 AND state <= 2) THEN 'action_run'
    WHEN EXISTS (SELECT FROM test_runs WHERE repository_id = $1 AND finished_at IS NULL) THEN 'test_run'
    ELSE '' END`

var repositoryRunningRefusals = map[string]error{
	"preview": errTrackPreviewRuns, "terminal": errTrackTerminalOpen,
	"action_run": errTrackActionRunOpen, "test_run": errTrackTestRunOpen,
}

// trackError maps the refusals of tracking, untracking and set-up to their codes.
func trackError(err error) error {
	switch {
	case errors.Is(err, errTrackRepositoryMissing):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errTrackNotTracked), errors.Is(err, errTrackHasProject), errors.Is(err, errTrackSettingUp),
		errors.Is(err, errTrackAgentChanged), errors.Is(err, errTrackPreviewRuns), errors.Is(err, errTrackTerminalOpen),
		errors.Is(err, errTrackActionRunOpen), errors.Is(err, errTrackTestRunOpen),
		errors.Is(err, errLocalRepositoryAgentRunning), errors.Is(err, errLocalRepositoryChanged), errors.Is(err, errProjectMergeOpen),
		errors.Is(err, errRepositoryRootUnusable), errors.Is(err, errProjectHarnessUnsupported),
		errors.Is(err, errRepositoryNameReserved), errors.Is(err, selection.ErrLevelNotOffered):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errSetupFolderOnMachine), errors.Is(err, errProjectRepositoryHasAgent):
		return connect.NewError(connect.CodeAlreadyExists, err)
	default:
		return folderOperationError(err)
	}
}
