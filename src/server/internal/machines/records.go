package machines

import (
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var errRenameWaiting = store.NewDomainError("Approve this machine before you rename it.")

// CreateRunnerToken issues a fresh join token for a machine that does not host the server.
func (s *Service) CreateRunnerToken(ctx context.Context, req *connect.Request[lgtmv1.CreateRunnerTokenRequest]) (*connect.Response[lgtmv1.CreateRunnerTokenResponse], error) {
	if _, present := req.Header()[http.CanonicalHeaderKey(store.RequestKeyHeader)]; present {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("This call does not accept a request key."))
	}
	token, err := s.createInvitation(ctx, req.Msg.ConfirmedAddress, req.Msg.SameHost, nil)
	if err != nil {
		return nil, recordError(err)
	}
	res := connect.NewResponse(&lgtmv1.CreateRunnerTokenResponse{
		TokenId: token.ID, Token: token.Text, ExpiresAt: timestamppb.New(token.ExpiresAt), Address: token.Address,
	})
	res.Header().Set("Cache-Control", "no-store")
	return res, nil
}

// RevokeRunnerToken revokes the token and removes the machine if it still waits for approval.
func (s *Service) RevokeRunnerToken(ctx context.Context, req *connect.Request[lgtmv1.RevokeRunnerTokenRequest]) (*connect.Response[lgtmv1.RevokeRunnerTokenResponse], error) {
	id := req.Msg.GetTokenId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceRevokeRunnerTokenProcedure, id)
	err := s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		machineID, err := s.tokens.Revoke(ctx, tx, id)
		if err != nil || machineID == "" {
			return err
		}
		deleted, err := s.registry.DeleteWaiting(ctx, tx, machineID)
		if err != nil || !deleted || s.link == nil {
			return err
		}
		return s.link.Forget(ctx, tx, machineID)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RevokeRunnerTokenResponse{}), nil
}

// RemoveRunner deletes a machine of any standing.
func (s *Service) RemoveRunner(ctx context.Context, req *connect.Request[lgtmv1.RemoveRunnerRequest]) (*connect.Response[lgtmv1.RemoveRunnerResponse], error) {
	id := req.Msg.GetId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceRemoveRunnerProcedure, id)
	err := s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		if err := s.registry.Delete(ctx, tx, id); err != nil {
			return err
		}
		if s.link != nil {
			return s.link.Forget(ctx, tx, id)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RemoveRunnerResponse{}), nil
}

// ApproveRunner approves a waiting machine and returns its projection from the same write.
func (s *Service) ApproveRunner(ctx context.Context, req *connect.Request[lgtmv1.ApproveRunnerRequest]) (*connect.Response[lgtmv1.ApproveRunnerResponse], error) {
	name, err := NormalizeName(req.Msg.GetName())
	if err != nil {
		return nil, recordError(err)
	}
	id := req.Msg.GetId()
	// The roles join the receipt only when the request names one, so that a request without roles
	// keeps the receipt it had before stage 2.
	fields := []string{id, name}
	if req.Msg.GetRunsAgents() || req.Msg.GetRunsTests() || req.Msg.GetRunsPreviews() {
		fields = append(fields, strconv.FormatBool(req.Msg.GetRunsAgents()), strconv.FormatBool(req.Msg.GetRunsTests()), strconv.FormatBool(req.Msg.GetRunsPreviews()))
	}
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceApproveRunnerProcedure, fields...)
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		// The approval dialog sends all roles, which are stored before the approval so that the
		// approval raises the revision once. A request that omits the roles keeps the stored
		// roles, which run agents only, because the contract cannot tell an absent switch from one
		// that is off. Stage 2, part 11.
		if runsAgents, runsTests := req.Msg.GetRunsAgents(), req.Msg.GetRunsTests(); runsAgents || runsTests || req.Msg.GetRunsPreviews() {
			if _, err := s.registry.Lock(ctx, tx, id); err != nil {
				return nil, err
			}
			if _, err := s.registry.SetRoles(ctx, tx, id, runsAgents, runsTests, req.Msg.GetRunsPreviews(), 0); err != nil {
				return nil, err
			}
		}
		if err := s.registry.SetApproved(ctx, tx, id, name); err != nil {
			return nil, err
		}
		machine, err := s.registry.Get(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if err := s.enqueueStanding(ctx, tx, machine); err != nil {
			return nil, err
		}
		client, err := s.projectOne(ctx, tx, machine)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&lgtmv1.ApproveRunnerResponse{Runner: client})
	})
	if err != nil {
		return nil, recordError(err)
	}
	var response lgtmv1.ApproveRunnerResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, recordError(err)
	}
	return connect.NewResponse(&response), nil
}

// RenameRunner changes the name of an approved machine.
func (s *Service) RenameRunner(ctx context.Context, req *connect.Request[lgtmv1.RenameRunnerRequest]) (*connect.Response[lgtmv1.RenameRunnerResponse], error) {
	name, err := NormalizeName(req.Msg.GetName())
	if err != nil {
		return nil, recordError(err)
	}
	id := req.Msg.GetId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceRenameRunnerProcedure, id, name)
	err = s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		if machine.Approval == ApprovalWaiting {
			return errRenameWaiting
		}
		changed, err := s.registry.SetName(ctx, tx, id, name)
		if err != nil || !changed || s.commands == nil {
			return err
		}
		machine, err = s.registry.Get(ctx, tx, id)
		if err != nil {
			return err
		}
		return s.enqueueStanding(ctx, tx, machine)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RenameRunnerResponse{}), nil
}

// errHoldsAgentWork refuses to turn "Agents" off while the machine holds a repository or a living
// agent (rule 3 of part 11).
var errHoldsAgentWork = store.NewDomainError("The machine holds a repository or a running agent.")

// errTooManySlots refuses more test slots than the machine has processors.
var errTooManySlots = store.NewDomainError("The test slots must be 1 to the number of processors of the machine.")

// SetRunnerRoles sets the roles and the test slots of a machine. At least one role is on, and
// "Agents" stays on while the machine holds a repository or a living agent. The machine receives
// its new standing. Stage 2, part 11.
func (s *Service) SetRunnerRoles(ctx context.Context, req *connect.Request[lgtmv1.SetRunnerRolesRequest]) (*connect.Response[lgtmv1.SetRunnerRolesResponse], error) {
	msg := req.Msg
	if !msg.GetRunsAgents() && !msg.GetRunsTests() && !msg.GetRunsPreviews() {
		return nil, recordError(ErrNoRole)
	}
	id := msg.GetId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceSetRunnerRolesProcedure, id,
		strconv.FormatBool(msg.GetRunsAgents()), strconv.FormatBool(msg.GetRunsTests()), strconv.FormatBool(msg.GetRunsPreviews()),
		strconv.FormatUint(uint64(msg.GetTestSlots()), 10))
	err := s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		if processors := machine.Processors(); msg.GetTestSlots() > 4096 ||
			(processors > 0 && msg.GetTestSlots() > processors) {
			return errTooManySlots
		}
		if machine.RunsAgents && !msg.GetRunsAgents() {
			var holds bool
			if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM repository_folders WHERE machine_id = $1)
    OR EXISTS (SELECT FROM agents WHERE machine_id = $1 AND state IN ('starting', 'working', 'idle'))`,
				id).Scan(&holds); err != nil {
				return err
			}
			if holds {
				return errHoldsAgentWork
			}
		}
		if machine.RunsPreviews && !msg.GetRunsPreviews() && s.stopPreviews != nil {
			if err := s.stopPreviews(ctx, tx, id); err != nil {
				return err
			}
		}
		rolesChanged := machine.RunsAgents != msg.GetRunsAgents() || machine.RunsTests != msg.GetRunsTests()
		changed, err := s.registry.SetRoles(ctx, tx, id, msg.GetRunsAgents(), msg.GetRunsTests(), msg.GetRunsPreviews(), msg.GetTestSlots())
		if err != nil || !changed || machine.Approval != ApprovalApproved {
			return err
		}
		machine, err = s.registry.Get(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.enqueueStanding(ctx, tx, machine); err != nil {
			return err
		}
		// A new connection scans automatically. On a live connection, queue
		// the scan after the standing so it probes only the newly enabled roles.
		if !rolesChanged || s.commands == nil || s.link == nil {
			return nil
		}
		presence, err := s.link.Presence(ctx, tx, []string{id})
		if err != nil || !presence[id].Held {
			return err
		}
		scan := &linkv1.Command{Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}}}
		return s.commands.Enqueue(ctx, tx, id, scan, 2*time.Minute)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.SetRunnerRolesResponse{}), nil
}

// withRoles adds the roles, the test slots, the processor type and the test tools of a machine to
// its projection. Stage 2, part 11.
func withRoles(machine Machine, client *lgtmv1.Runner) *lgtmv1.Runner {
	client.RunsAgents = machine.RunsAgents
	client.RunsTests = machine.RunsTests
	client.RunsPreviews = machine.RunsPreviews
	if !machine.RunsAgents {
		// A previous scan can outlive a role change, especially while offline.
		client.Harnesses = nil
	}
	client.TestSlots = machine.TestSlots
	var facts linkv1.Facts
	if proto.Unmarshal(machine.Facts, &facts) == nil && facts.Arch != nil {
		client.Arch = proto.String(facts.GetArch())
	}
	if found := machine.TestToolsFound(); found != nil {
		for _, tool := range found.GetTools() {
			client.TestTools = append(client.TestTools, &lgtmv1.InstalledHarness{Harness: tool.GetName(), Version: tool.Version})
		}
		client.TestMemoryCap = proto.Bool(found.GetMemoryCap())
	}
	return client
}

func (s *Service) enqueueStanding(ctx context.Context, tx *store.Tx, machine Machine) error {
	if s.commands == nil {
		return nil
	}
	command := &linkv1.Command{Action: &linkv1.Command_SetState{
		SetState: &linkv1.SetState{State: Standing(machine)},
	}}
	return s.commands.Enqueue(ctx, tx, machine.ID, command, time.Hour)
}

func recordRequest(header http.Header, procedure string, fields ...string) store.Request {
	key := header.Get(store.RequestKeyHeader)
	if key == "" {
		return store.Request{}
	}
	var fingerprint []byte
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	return store.Request{
		Key: key, Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
}

func (s *Service) writeRecordChange(ctx context.Context, req store.Request, change func(context.Context, *store.Tx) error) error {
	_, err := s.store.WriteOnce(ctx, req, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return nil, change(ctx, tx)
	})
	if err != nil {
		return recordError(err)
	}
	return nil
}

func recordError(err error) error {
	switch err {
	case ErrNoMachine, errNoInvitation:
		return connect.NewError(connect.CodeNotFound, err)
	case ErrNameTaken, store.ErrRequestKeyConflict:
		return connect.NewError(connect.CodeAlreadyExists, err)
	case ErrNotWaiting, errInvitationEnded, errInvitationJoined, errRenameWaiting, errNotOnline, errNotConnected, store.ErrRequestFingerprintUnavailable,
		errHoldsAgentWork:
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case ErrInvalidName, store.ErrInvalidRequestKey, store.ErrInvalidRequest, ErrNoRole, errTooManySlots, errResourceLevel:
		return connect.NewError(connect.CodeInvalidArgument, err)
	case ErrInvalidAddress, ErrNoCertificatePin, errConfirmAddress:
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errInvalidServerKey:
		return connect.NewError(connect.CodeInternal, err)
	}
	return publicerr.OrUnreachable(err)
}
