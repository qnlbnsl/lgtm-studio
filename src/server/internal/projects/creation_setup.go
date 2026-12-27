package projects

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type CreationHost interface {
	ClearCreationMarker(context.Context, *webv1.RepositoryCreation, string, string, int64)
	EnsureRepository(context.Context, *webv1.RepositoryCreation, string, string, int64, func() error) (int64, error)
	CreationToken(context.Context, *store.Tx, *webv1.RepositoryCreation, string, int64) (*linkv1.GetPushTokenResponse, error)
}

var errCreationAbsent = store.NewDomainError("No creation was started.")
var githubLogin = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)

func validateCreation(req *webv1.CreateRepositoryRequest) error {
	setup := req.GetSetup()
	if setup == nil {
		if req.GetCheckOnly() || req.GetStatusOnly() {
			return invalidFolderInput()
		}
		return nil
	}
	if len(setup.PreviousKey) > 256 || strings.ContainsRune(setup.PreviousKey, 0) {
		return invalidFolderInput()
	}
	if parent := setup.ParentFolder; parent != "" && (!link.ValidCloneParent(parent, req.Name) || !link.ValidCreationRoot(parent, req.Name, true)) {
		return invalidFolderInput()
	}
	if !projectfolder.ValidStarter(setup.Files) {
		return projectError(connect.CodeInvalidArgument, "The starter needs a .gitignore and up to 24 distinct, safe files totaling at most 32,768 bytes.")
	}
	if setup.Publish && (!setup.CreateRemote || len(setup.Files) == 0) {
		return projectError(connect.CodePermissionDenied, "Publication requires the new remote and reviewed files.")
	}
	if setup.CreateRemote {
		if setup.Host != "github.com" || !githubLogin.MatchString(setup.Account) {
			return projectError(connect.CodeInvalidArgument, "The selected GitHub account is invalid.")
		}
		if !githubLogin.MatchString(setup.Owner) {
			return projectError(connect.CodeInvalidArgument, "The GitHub owner or organization is invalid.")
		}
		if strings.HasSuffix(strings.ToLower(req.Name), ".git") || len(req.Name) > 100 {
			return projectError(connect.CodeInvalidArgument, "The repository name must be at most 100 characters and cannot end in .git.")
		}
	} else if setup.Host != "" || setup.Account != "" || setup.Owner != "" || setup.Public {
		return projectError(connect.CodePermissionDenied, "Creating a remote requires permission.")
	}
	return nil
}

func creationSeed(setup *webv1.RepositoryCreation, name string, stamp int64, probe bool) *linkv1.RepositorySeed {
	seed := &linkv1.RepositorySeed{Files: setup.Files, Probe: probe, Publish: setup.Publish, CommitTime: stamp}
	if setup.CreateRemote {
		seed.Origin = "https://github.com/" + setup.Owner + "/" + name + ".git"
	}
	return seed
}

// Keep the original operation, root, runner, commit time and approval. Only
// replace the command that completed. Two callers may observe the same probe.
func (s *Service) repeatCreation(ctx context.Context, id string, req *webv1.CreateRepositoryRequest, previous folderResult, remote int64, probe bool) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		m, err := s.registry.Lock(ctx, tx, req.RunnerId)
		if err != nil {
			return err
		}
		var current, root, state string
		var stamp, owner int64
		var workspace bool
		err = tx.QueryRow(ctx, "SELECT command_id,expected_root,creation_time,creation_workspace,state,creation_remote FROM folder_operations WHERE id=$1 AND machine_id=$2 FOR UPDATE", id, req.RunnerId).Scan(&current, &root, &stamp, &workspace, &state, &owner)
		if err != nil {
			return err
		}
		if owner != previous.remote {
			return store.ErrRequestKeyConflict
		}
		if current != previous.command || state != previous.state {
			// Another caller already advanced this operation. Wait for its result.
			return nil
		}
		presence, err := s.commands.Presence(ctx, tx, []string{req.RunnerId})
		if err != nil {
			return err
		}
		if m.Approval != machines.ApprovalApproved || !m.RunsAgents || !presence[req.RunnerId].Held {
			// The host has already created the remote. Record it and the
			// definite non-dispatch together, before offering an edited retry.
			if !probe && remote > 0 && previous.saved == nil {
				_, err := tx.Exec(ctx, `UPDATE folder_operations SET creation_remote=$2, state='failed',reply=NULL,failure='not_taken' WHERE id=$1`, id, remote)
				return err
			}
			return errFolderMachineUnavailable
		}
		command := &linkv1.MakeRepository{OperationId: id, Name: req.Name, ExpectedRoot: root, UseWorkspace: workspace, Seed: creationSeed(req.Setup, req.Name, stamp, probe)}
		if previous.saved != nil {
			var saved webv1.CreateRepositoryResponse
			if probe || proto.Unmarshal(previous.saved, &saved) != nil || !saved.PublicationFailed || saved.Repository.GetFirstCommit() == "" {
				return errInvalidFolderReply
			}
			command.Seed.PublicationCommit = saved.Repository.GetFirstCommit()
		}
		next, err := s.commands.EnqueueCommand(ctx, tx, req.RunnerId, &linkv1.Command{Action: &linkv1.Command_MakeRepository{MakeRepository: command}}, folderCommandTTL)
		if err != nil {
			return err
		}
		// A lost creation report may hide a folder. A refused follow-up
		// probe cannot establish that the remote is free to transfer.
		_, err = tx.Exec(ctx, `UPDATE folder_operations SET command_id=$2,state='open',failure=NULL,reply=NULL,
   creation_has_folder=creation_has_folder OR (state='unknown' AND NOT creation_probe),
   creation_probe=$3,creation_remote=$4,creation_host_state=CASE WHEN creation_host_state='absent' THEN '' ELSE creation_host_state END,
   retention_started_at=NULL,deferred_outcome=NULL WHERE id=$1`, id, next, probe, remote)
		return err
	})
}

func (s *Service) continueCreation(ctx context.Context, id string, req *webv1.CreateRepositoryRequest, result folderResult, out *webv1.CreateRepositoryResponse) error {
	setup := req.Setup
	slug := setup.Owner + "/" + req.Name
	if result.hostState == "transferred" {
		return folderOperationError(store.ErrRequestKeyConflict)
	}
	// Only a replay has an observed command. A new hosted operation already
	// starts with a read-only command, so it does not need a second probe.
	replay := result.command != ""
	// Publication has a separate outcome. Even a lost command, timeout or
	// refusal must leave the durable local result available to the caller.
	if result.saved != nil {
		if proto.Unmarshal(result.saved, out) != nil {
			return errInvalidFolderReply
		}
		if !out.PublicationFailed || req.StatusOnly || req.CheckOnly || s.CreationHost == nil {
			return nil
		}
		if result.state != "open" {
			if err := s.repeatCreation(ctx, id, req, result, result.remote, false); err != nil {
				return nil
			}
		}
		latest, err := s.waitFolderOperation(ctx, id)
		if err != nil || latest.saved == nil {
			return nil
		}
		return proto.Unmarshal(latest.saved, out)
	}
	if result.state == "open" {
		var err error
		result, err = s.waitFolderOperation(ctx, id)
		if err != nil {
			return folderOperationError(err)
		}
	}
	readReply := func() error {
		if result.state == "succeeded" && proto.Unmarshal(result.reply, out) != nil {
			return projectError(connect.CodeInternal, messageProjectInternal)
		}
		return nil
	}
	if err := readReply(); err != nil || out.Repository != nil {
		return err
	}

	// An unknown result can hide a published folder. A status request may
	// inspect it, but must never create a local folder, remote or commit.
	inspect := replay && !req.StatusOnly && !req.CheckOnly && (result.state == "succeeded" || result.state == "failed" && result.failure != "machine_removed")
	if inspect || result.state == "unknown" && (replay || req.StatusOnly) {
		err := s.repeatCreation(ctx, id, req, result, result.remote, true)
		if err == nil {
			var probed folderResult
			probed, err = s.waitFolderOperation(ctx, id)
			if err == nil {
				result = probed
				if err := readReply(); err != nil || out.Repository != nil {
					return err
				}
			}
		}
		if err != nil {
			if !req.StatusOnly {
				return folderOperationError(err)
			}
			out.Pending = true
		}
	}
	if result.remote > 0 {
		out.RemoteCreated = slug
	}
	if req.StatusOnly {
		if result.state == "failed" {
			return creationFailure(result, slug)
		}
		if setup.CreateRemote && result.remote == 0 && result.hostState != "absent" && s.CreationHost != nil {
			found, err := s.CreationHost.EnsureRepository(ctx, setup, req.Name, id, 0, nil)
			if err != nil {
				return err
			}
			if found != 0 {
				out.RemoteCreated = slug
			} else {
				out.Pending = true
			}
		}
		out.Pending = out.Pending || result.state == "unknown"
		return nil
	}
	if result.state != "succeeded" {
		return creationFailure(result, slug)
	}
	remote := result.remote
	if setup.CreateRemote {
		if s.CreationHost == nil {
			return projectError(connect.CodeUnavailable, "GitHub is unavailable.")
		}
		var beforePost func() error
		if req.CheckOnly && setup.PreviousKey != "" {
			if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				var err error
				remote, err = previousRemote(ctx, tx, req, false)
				return err
			}); err != nil {
				return folderOperationError(err)
			}
		} else if !req.CheckOnly {
			beforePost = func() error { return s.creationHostState(ctx, id, result.command, "posting") }
		}
		var err error
		remote, err = s.CreationHost.EnsureRepository(ctx, setup, req.Name, id, remote, beforePost)
		if err != nil {
			if !req.CheckOnly && connect.CodeOf(err) == connect.CodeUnavailable && result.remote == 0 {
				if saveErr := s.creationHostState(ctx, id, result.command, "absent"); saveErr != nil {
					return folderOperationError(saveErr)
				}
			}
			return err
		}
	}
	if req.CheckOnly {
		return nil
	}
	if err := s.repeatCreation(ctx, id, req, result, remote, false); err != nil {
		return folderOperationError(err)
	}
	if remote > 0 {
		s.CreationHost.ClearCreationMarker(ctx, setup, req.Name, id, remote)
	}
	var err error
	result, err = s.waitFolderOperation(ctx, id)
	if err != nil {
		return folderOperationError(err)
	}
	if result.state != "succeeded" {
		return creationFailure(result, slug)
	}
	return readReply()
}

// The setup stays editable after a refusal. Report any remote that remains
// even if the next draft selects a different name or host.
func creationFailure(result folderResult, slug string) error {
	err := storedFolderFailure(result.failure)
	if result.failure == "not_taken" {
		err = projectError(connect.CodeFailedPrecondition, "The machine did not take the folder command.")
	}
	var refusal *connect.Error
	if result.remote > 0 && errors.As(err, &refusal) {
		if detail, e := connect.NewErrorDetail(&webv1.CreateRepositoryResponse{RemoteCreated: slug}); e == nil {
			refusal.AddDetail(detail)
		}
	}
	return err
}

// Once a POST might have left the server, an unavailable response or an
// empty lookup cannot prove absence. Never downgrade that state on replay.
func (s *Service) creationHostState(ctx context.Context, id, command, state string) error {
	return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var updated string
		err := tx.QueryRow(ctx, `UPDATE folder_operations SET creation_host_state=CASE WHEN creation_host_state='posting' THEN creation_host_state ELSE $3 END
 WHERE id=$1 AND command_id=$2 RETURNING id`, id, command, state).Scan(&updated)
		return err
	})
}

// CreationToken ties the user's separate publication approval to the current
// stream, the selected runner and the one unexpired creation command.
func (s *Service) CreationToken(ctx context.Context, tx *store.Tx, machine, id string) (*linkv1.GetPushTokenResponse, error) {
	var plan []byte
	var name string
	var remote int64
	err := tx.QueryRow(ctx, `SELECT o.creation_plan,o.requested_name,o.creation_remote FROM folder_operations o
 JOIN link_commands c ON c.id=o.command_id AND c.machine_id=o.machine_id
 JOIN link_connections l ON l.machine_id=c.machine_id AND l.stream_id=c.sent_stream_id
 WHERE o.id=$1 AND o.machine_id=$2 AND o.state='open' AND o.kind='create' AND NOT o.creation_probe
 AND c.action='make_repository' AND c.dispatched AND c.outcome IS NULL AND c.staged_outcome IS NULL AND c.expires_at>clock_timestamp()`, id, machine).Scan(&plan, &name, &remote)
	var setup webv1.RepositoryCreation
	if err != nil || s.CreationHost == nil || proto.Unmarshal(plan, &setup) != nil || !setup.Publish || !setup.CreateRemote || remote <= 0 {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("There is no authorized publication for this operation."))
	}
	return s.CreationHost.CreationToken(ctx, tx, &setup, name, remote)
}
