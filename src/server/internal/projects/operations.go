package projects

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	folderCommandTTL   = 20 * time.Second
	folderWaitLimit    = 25 * time.Second
	folderPollInterval = 250 * time.Millisecond
	maxTypedPathBytes  = 4096
)

var projectID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type folderRequest struct {
	kind          string
	procedure     string
	machineID     string
	typedPath     string
	targetID      *string
	requestedName string
	creation      *webv1.CreateRepositoryRequest
}

type folderResult struct {
	state     string
	reply     []byte
	failure   string
	command   string
	remote    int64
	saved     []byte
	hostState string
}

// InspectFolder starts or replays an inspection of a folder on a machine.
func (s *Service) InspectFolder(ctx context.Context, req *connect.Request[webv1.InspectFolderRequest]) (*connect.Response[webv1.InspectFolderResponse], error) {
	var response webv1.InspectFolderResponse
	if err := s.runFolderOperation(ctx, req.Header(), folderRequest{
		kind: "inspect", procedure: lgtmv1connect.ProjectServiceInspectFolderProcedure,
		machineID: req.Msg.GetRunnerId(), typedPath: req.Msg.GetPath(),
	}, &response); err != nil {
		return nil, err
	}
	return connect.NewResponse(&response), nil
}

// AddRepository starts or replays an operation to save or attach a repository folder.
func (s *Service) AddRepository(ctx context.Context, req *connect.Request[webv1.AddRepositoryRequest]) (*connect.Response[webv1.AddRepositoryResponse], error) {
	if req.Msg == nil {
		return nil, invalidFolderInput()
	}
	var response webv1.AddRepositoryResponse
	if err := s.runFolderOperation(ctx, req.Header(), folderRequest{
		kind: "add", procedure: lgtmv1connect.ProjectServiceAddRepositoryProcedure,
		machineID: req.Msg.GetRunnerId(), typedPath: req.Msg.GetPath(), targetID: req.Msg.RepositoryId,
	}, &response); err != nil {
		return nil, err
	}
	return connect.NewResponse(&response), nil
}

// errMachineRunsNoAgents refuses a repository on a machine without the role "Agents" (rule 5 of
// stage 2, part 11).
var errMachineRunsNoAgents = store.NewDomainError("The machine does not run agents.")

func (s *Service) runFolderOperation(ctx context.Context, header http.Header, request folderRequest, response proto.Message) error {
	if !projectID.MatchString(request.machineID) {
		return invalidFolderInput()
	}
	if request.kind == "create" {
		if !validRepositoryCreationName(request.requestedName) {
			return projectError(connect.CodeInvalidArgument, "The repository name is invalid.")
		}
		if reservedRepositoryName(request.requestedName) {
			return connect.NewError(connect.CodeInvalidArgument, errRepositoryNameReserved)
		}
	} else if !validTypedFolderPath(request.typedPath) || (request.targetID != nil && !projectID.MatchString(*request.targetID)) {
		return invalidFolderInput()
	}
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 {
		return folderOperationError(store.ErrInvalidRequestKey)
	}
	// Store checks the key's text and byte limit before opening its transaction.
	key := keys[0]
	result := folderResult{state: "open"}
	savedID, err := s.store.WriteOnceRetained(ctx, request.receipt(key),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			if request.creation.GetStatusOnly() {
				return nil, errCreationAbsent
			}
			return s.startFolderOperation(ctx, tx, key, request)
		},
		func(ctx context.Context, tx *store.Tx, savedID []byte) error {
			var err error
			result, err = readFolderResult(ctx, tx, string(savedID))
			return err
		},
	)
	if err != nil {
		if errors.Is(err, errCreationAbsent) {
			return nil
		}
		if errors.Is(err, errRepositoryRootUnusable) {
			return connect.NewError(connect.CodeFailedPrecondition, errRepositoryRootUnusable)
		}
		if errors.Is(err, errMachineRunsNoAgents) {
			return connect.NewError(connect.CodeFailedPrecondition, errMachineRunsNoAgents)
		}
		if errors.Is(err, errRepositoryDestinationAttached) {
			return connect.NewError(connect.CodeAlreadyExists, errRepositoryDestinationAttached)
		}
		return folderOperationError(err)
	}
	if request.creation.GetSetup() != nil {
		return s.continueCreation(ctx, string(savedID), request.creation, result, response.(*webv1.CreateRepositoryResponse))
	}
	if result.state == "open" {
		result, err = s.waitFolderOperation(ctx, string(savedID))
		if err != nil {
			return folderOperationError(err)
		}
	}
	switch result.state {
	case "succeeded":
		if proto.Unmarshal(result.reply, response) == nil {
			return nil
		}
	case "failed", "unknown":
		return storedFolderFailure(result.failure)
	}
	return projectError(connect.CodeInternal, messageProjectInternal)
}

func validTypedFolderPath(value string) bool {
	return len(value) <= maxTypedPathBytes && utf8.ValidString(value) && strings.IndexByte(value, 0) < 0 &&
		(runnerpath.Absolute(value) || value == "~" || strings.HasPrefix(value, "~/"))
}

func (r folderRequest) receipt(key string) store.Request {
	input := r.typedPath
	if r.kind == "create" {
		input = r.requestedName
	}
	fields := []string{r.machineID, input}
	if setup := r.creation.GetSetup(); setup != nil {
		plan, _ := proto.MarshalOptions{Deterministic: true}.Marshal(setup)
		fields = append(fields, string(plan), "create")
		if r.creation.CheckOnly {
			fields[len(fields)-1] = "check"
		}
	}
	if r.kind == "add" {
		target := ""
		if r.targetID != nil {
			target = *r.targetID
		}
		fields = append(fields, target)
	}
	var fingerprint []byte
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	return store.Request{
		Key: key, Caller: "owner", Procedure: r.procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
}

func (s *Service) startFolderOperation(ctx context.Context, tx *store.Tx, key string, request folderRequest) ([]byte, error) {
	machine, err := s.registry.Lock(ctx, tx, request.machineID)
	if err != nil {
		return nil, err
	}
	if machine.Approval != machines.ApprovalApproved || machine.Starting() || s.commands == nil {
		return nil, errFolderMachineUnavailable
	}
	if !machine.RunsAgents {
		return nil, errMachineRunsNoAgents
	}
	presence, err := s.commands.Presence(ctx, tx, []string{request.machineID})
	if err != nil {
		return nil, err
	}
	if !presence[request.machineID].Held {
		return nil, errFolderMachineUnavailable
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	var command linkv1.Command
	var requestedName, expectedRoot *string
	if request.kind == "create" {
		root, workspace := request.creation.GetSetup().GetParentFolder(), true
		if root == "" {
			root, workspace, err = s.repositoryCreationRoot(ctx, tx, request.machineID, request.requestedName)
		}
		if err != nil {
			return nil, err
		}
		// The runner has a single creation slot. Reject a racing request for
		// this destination while still holding the machine lock.
		if request.creation.GetSetup() != nil {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM folder_operations
    WHERE machine_id=$1 AND expected_root=$2 AND requested_name=$3 AND kind='create' AND state='open')`,
				request.machineID, root, request.requestedName).Scan(&taken); err != nil {
				return nil, err
			}
			if taken {
				return nil, errRepositoryDestinationAttached
			}
		}
		// Make never takes a destination that is already an attached folder, so that a creation
		// report can only describe a folder attached after the creation began (issue 2033).
		if attached, err := attachedDestination(ctx, tx, request.machineID, root, request.requestedName); err != nil {
			return nil, err
		} else if attached {
			return nil, errRepositoryDestinationAttached
		}
		requestedName, expectedRoot = &request.requestedName, &root
		command.Action = &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
			OperationId: id, Name: request.requestedName, ExpectedRoot: root, UseWorkspace: workspace,
		}}
	} else {
		// The server compares the reported facts with the folder that it holds at the resolved path
		// when the report arrives (issue 2033).
		command.Action = &linkv1.Command_LookAtFolder{LookAtFolder: &linkv1.LookAtFolder{
			OperationId: id, Path: request.typedPath, SaveCheckout: request.kind == "add",
		}}
	}
	var plan []byte
	var probe, workspace bool
	var stamp, remote int64
	if setup := request.creation.GetSetup(); setup != nil {
		// A changed draft may carry the remote left by its failed predecessor.
		// The runner must still find a free folder. Never take over another
		// operation’s local files or a remote identified only by its name.
		if !request.creation.CheckOnly {
			remote, err = previousRemote(ctx, tx, request.creation, true)
			if err != nil {
				return nil, err
			}
		}
		stamp = time.Now().Unix()
		plan, err = proto.Marshal(setup)
		if err != nil {
			return nil, err
		}
		probe = request.creation.CheckOnly || setup.CreateRemote
		workspace = command.GetMakeRepository().UseWorkspace
		command.GetMakeRepository().Seed = creationSeed(setup, request.requestedName, stamp, probe)
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, request.machineID, &command, folderCommandTTL)
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO folder_operations (id, machine_id, request_key, kind, target_repository_id, command_id, state, requested_name, expected_root, creation_plan, creation_probe, creation_time, creation_workspace,creation_remote)
VALUES ($1, $2, $3, $4, $5, $6, 'open', $7, $8, $9, $10, $11, $12,$13)`,
		id, request.machineID, key, request.kind, request.targetID, commandID, requestedName, expectedRoot, plan, probe, stamp, workspace, remote)
	if err != nil {
		return nil, err
	}
	return []byte(id), nil
}

// A check can inspect a predecessor's remote but never owns its identifier.
// A real successor claims it in the transaction that records the new operation.
func previousRemote(ctx context.Context, tx *store.Tx, req *webv1.CreateRepositoryRequest, claim bool) (int64, error) {
	setup := req.Setup
	if !setup.CreateRemote || setup.PreviousKey == "" {
		return 0, nil
	}
	var previous string
	var prior []byte
	var remote int64
	err := tx.QueryRow(ctx, `SELECT id,creation_plan,creation_remote FROM folder_operations
 WHERE request_key=$1 AND kind='create' AND state='failed' AND requested_name=$2
 AND creation_remote>0 AND creation_saved IS NULL AND NOT creation_has_folder FOR UPDATE`, setup.PreviousKey, req.Name).Scan(&previous, &prior, &remote)
	if err == pgx.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var old webv1.RepositoryCreation
	if proto.Unmarshal(prior, &old) != nil || !old.CreateRemote || old.Host != setup.Host || !strings.EqualFold(old.Owner, setup.Owner) || old.Public != setup.Public {
		return 0, nil
	}
	if claim {
		_, err = tx.Exec(ctx, "UPDATE folder_operations SET creation_remote=0,creation_host_state='transferred' WHERE id=$1", previous)
	}
	return remote, err
}

func readFolderResult(ctx context.Context, q machines.Querier, id string) (folderResult, error) {
	var result folderResult
	// Scanning BYTEA into a byte slice copies the reply while the read transaction is open.
	err := q.QueryRow(ctx, `
SELECT state, reply, COALESCE(failure, ''), command_id, creation_remote, creation_saved,creation_host_state FROM folder_operations WHERE id = $1`, id).
		Scan(&result.state, &result.reply, &result.failure, &result.command, &result.remote, &result.saved, &result.hostState)
	return result, err
}

func (s *Service) waitFolderOperation(ctx context.Context, id string) (folderResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.limits.FolderWait)
	defer cancel()
	ticker := time.NewTicker(folderPollInterval)
	defer ticker.Stop()
	for {
		var result folderResult
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			result, err = readFolderResult(ctx, tx, id)
			return err
		})
		if err := ctx.Err(); err != nil {
			return folderResult{}, folderWaitError(err)
		}
		if err != nil {
			return folderResult{}, errFolderWaitRead
		}
		if result.state != "open" {
			return result, nil
		}
		select {
		case <-ctx.Done():
			return folderResult{}, folderWaitError(ctx.Err())
		case <-ticker.C:
		}
	}
}

// forgetTypedPath blanks the typed path in the stored command of a folder operation that settles in
// the caller's write, while the command still waits for its outcome. A credential pasted into "Add
// repository" by mistake then stays no longer than the operation needs it (issue 1677). The
// operation's row never holds the typed path, the request's receipt keeps only a digest of it, a
// settled command keeps no payload, and no log or watch carries it. A command that is sent again
// after a reconnect names no path, and the runner refuses it, which no open operation awaits.
func forgetTypedPath(ctx context.Context, tx *store.Tx, machineID, commandID string) error {
	var payload []byte
	err := tx.QueryRow(ctx, `
SELECT payload FROM link_commands WHERE id = $1 AND machine_id = $2 AND outcome IS NULL FOR UPDATE`,
		commandID, machineID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var command linkv1.Command
	if err := proto.Unmarshal(payload, &command); err != nil {
		return err
	}
	look := command.GetLookAtFolder()
	if look == nil || look.GetPath() == "" {
		return nil
	}
	look.Path = ""
	if payload, err = proto.Marshal(&command); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE link_commands SET payload = $2 WHERE id = $1", commandID, payload)
	return err
}
