package machines

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var (
	errNotOnline    = store.NewDomainError("This machine is not online.")
	errNotConnected = store.NewDomainError("This machine is not connected.")
)

// ScanRunnerHarnesses queues a harness scan for an online machine.
func (s *Service) ScanRunnerHarnesses(ctx context.Context, req *connect.Request[lgtmv1.ScanRunnerHarnessesRequest]) (*connect.Response[lgtmv1.ScanRunnerHarnessesResponse], error) {
	id := req.Msg.GetId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceScanRunnerHarnessesProcedure, id)
	command := &linkv1.Command{Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}}}
	if err := s.queueConnectedAction(ctx, write, id, command, errNotOnline); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.ScanRunnerHarnessesResponse{}), nil
}

// ReconnectRunner queues a restart for an approved machine with a live connection.
func (s *Service) ReconnectRunner(ctx context.Context, req *connect.Request[lgtmv1.ReconnectRunnerRequest]) (*connect.Response[lgtmv1.ReconnectRunnerResponse], error) {
	id := req.Msg.GetId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceReconnectRunnerProcedure, id)
	command := &linkv1.Command{Action: &linkv1.Command_Restart{Restart: &linkv1.Restart{}}}
	if err := s.queueConnectedAction(ctx, write, id, command, errNotConnected); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.ReconnectRunnerResponse{}), nil
}

func (s *Service) queueConnectedAction(ctx context.Context, write store.Request, id string, command *linkv1.Command, refusal error) error {
	return s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		if machine.Approval != ApprovalApproved || s.commands == nil || s.link == nil {
			return refusal
		}
		rows, err := s.link.Presence(ctx, tx, []string{id})
		if err != nil {
			return err
		}
		presence := rows[id]
		if !presence.Held {
			return refusal
		}
		if command.GetScanHarnesses() != nil && (!presence.FactsReceived || !presence.HarnessesReceived) {
			return refusal
		}
		return s.commands.Enqueue(ctx, tx, id, command, 2*time.Minute)
	})
}

// CheckHarnessInstall checks the requested operation against the current inventory.
// The caller queues the installation while still holding the machine lock.
func (s *Service) CheckHarnessInstall(ctx context.Context, tx *store.Tx, id, harness string, update bool) error {
	precondition := func(message string) error {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New(message))
	}
	if harness != "claude" && harness != "codex" && harness != "antigravity" && harness != "cursor" && harness != "opencode" {
		return precondition("This harness cannot be installed from LGTM Studio.")
	}
	machine, err := s.registry.Lock(ctx, tx, id)
	if errors.Is(err, ErrNoMachine) {
		return precondition(errNotOnline.Error())
	}
	if err != nil {
		return err
	}
	if machine.Approval != ApprovalApproved || s.link == nil {
		return precondition(errNotOnline.Error())
	}
	if !machine.RunsAgents {
		return precondition("This machine needs the Agents role to install a harness.")
	}
	presence, err := s.link.Presence(ctx, tx, []string{id})
	if err != nil {
		return err
	}
	if online := presence[id]; !online.Held || !online.FactsReceived || !online.HarnessesReceived {
		return precondition(errNotOnline.Error())
	}
	var inventory linkv1.HarnessesFound
	if err := proto.Unmarshal(machine.Harnesses, &inventory); err != nil {
		return err
	}
	for _, found := range inventory.GetHarnesses() {
		if found.GetName() == harness && found.GetVersion() != "" {
			// An Antigravity scan can see an executable outside the verified pin cache.
			if !update && harness != "antigravity" {
				return precondition("This harness is already installed on the machine.")
			}
			return nil
		}
	}
	if update {
		return precondition("This harness is no longer installed. Scan the machine again.")
	}
	return nil
}

// WithLocalAccounts wires the desktop check only on the local server.
func (s *Service) WithLocalAccounts(check func(context.Context, *store.Tx, Machine) error) *Service {
	service := *s
	service.localAccounts = check
	return &service
}

// RecheckLocalAccounts targets only the approved runner that hosts this server.
// It neither enrolls a runner nor changes the preferred account.
func (s *Service) RecheckLocalAccounts(ctx context.Context, req *connect.Request[lgtmv1.RecheckLocalAccountsRequest]) (*connect.Response[lgtmv1.RecheckLocalAccountsResponse], error) {
	if s.localAccounts == nil || s.access == nil || s.link == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("Local account checks require the desktop server."))
	}
	id := req.Msg.GetId()
	write := recordRequest(req.Header(), lgtmv1connect.RunnerServiceRecheckLocalAccountsProcedure, id)
	err := s.writeRecordChange(ctx, write, func(ctx context.Context, tx *store.Tx) error {
		machine, err := s.registry.Lock(ctx, tx, id)
		if err != nil {
			return err
		}
		if !machine.HostsServer || machine.Approval != ApprovalApproved {
			return errNotConnected
		}
		rows, err := s.link.Presence(ctx, tx, []string{id})
		if err != nil {
			return err
		}
		if online := rows[id]; !online.Held || !online.FactsReceived || !online.HarnessesReceived {
			return errNotOnline
		}
		return s.localAccounts(ctx, tx, machine)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RecheckLocalAccountsResponse{}), nil
}
