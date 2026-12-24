package machines

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// An invitation is the owner's request to add the computer that a desktop runs on. The desktop asks
// for it after a sign-in, and the server keeps a canceled one, so that a restart does not ask again.

// machinesRefreshKey is the key of the machines watch that asks for a new snapshot.
const machinesRefreshKey = "!refresh"

var (
	errNoInvitation      = store.NewDomainError("No request has that id.")
	errInvitationEnded   = store.NewDomainError("This request has ended. Request this computer again.")
	errInvitationJoined  = store.NewDomainError("This computer has already joined. Remove its machine instead.")
	errInvitationLocal   = errors.New("This server accepts another computer at an address that its owner confirms.")
	errInvalidInvitation = errors.New("A request needs the name and the identity of a computer.")
)

type invitation struct {
	id, hostName, state, tokenID, machineID string
	hostKey                                 []byte
	requestedAt                             time.Time
	canceledAt                              *time.Time
}

const invitationColumns = `id, host_key, host_name, state, requested_at, canceled_at, token_id, machine_id`

func scanInvitation(row pgx.Row) (invitation, error) {
	var i invitation
	err := row.Scan(&i.id, &i.hostKey, &i.hostName, &i.state, &i.requestedAt, &i.canceledAt, &i.tokenID, &i.machineID)
	return i, err
}

func (i invitation) project() *lgtmv1.RunnerInvitation {
	out := &lgtmv1.RunnerInvitation{
		Id: i.id, HostName: i.hostName, HostKey: i.hostKey, RequestedAt: timestamppb.New(i.requestedAt),
		State: lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_OPEN,
	}
	if i.canceledAt != nil {
		out.State = lgtmv1.RunnerInvitationState_RUNNER_INVITATION_STATE_CANCELED
		out.CanceledAt = timestamppb.New(*i.canceledAt)
	}
	return out
}

// lockHost serializes the joins and the requests of one computer for the rest of the write. Every
// write takes this lock before the row of an invitation or of a token, so that two never wait for
// each other.
func lockHost(ctx context.Context, tx *store.Tx, hostKey []byte) error {
	_, err := tx.Exec(ctx, `
INSERT INTO runner_hosts (host_key) VALUES ($1)
ON CONFLICT (host_key) DO UPDATE SET host_key = excluded.host_key`, hostKey)
	return err
}

// hostMachine returns the machine of a computer, the server's own runner first, or an empty id.
func hostMachine(ctx context.Context, tx *store.Tx, hostKey []byte) (id string, hostsServer bool, err error) {
	err = tx.QueryRow(ctx, `
SELECT id, hosts_server FROM machines WHERE host_key = $1
ORDER BY hosts_server DESC, joined_at, id LIMIT 1`, hostKey).Scan(&id, &hostsServer)
	if err == pgx.ErrNoRows {
		return "", false, nil
	}
	return id, hostsServer, err
}

// RequestRunnerInvitation returns the open or canceled request of a computer, or makes one.
func (s *Service) RequestRunnerInvitation(ctx context.Context, req *connect.Request[lgtmv1.RequestRunnerInvitationRequest]) (*connect.Response[lgtmv1.RequestRunnerInvitationResponse], error) {
	if s.access != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errInvitationLocal)
	}
	name, key := req.Msg.GetHostName(), req.Msg.GetHostKey()
	if len(key) != 32 || name == "" || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidInvitation)
	}
	id, err := store.NewID()
	if err != nil {
		return nil, recordError(err)
	}
	reply := &lgtmv1.RequestRunnerInvitationResponse{}
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := lockHost(ctx, tx, key); err != nil {
			return err
		}
		machine, _, err := hostMachine(ctx, tx, key)
		if err != nil {
			return err
		}
		if machine != "" {
			reply = &lgtmv1.RequestRunnerInvitationResponse{RunnerId: machine}
			return nil
		}
		latest, err := scanInvitation(tx.QueryRow(ctx, `
SELECT `+invitationColumns+` FROM runner_invitations WHERE host_key = $1 AND state <> 'replaced'`, key))
		if err != nil && err != pgx.ErrNoRows {
			return err
		}
		// A joined request without its machine has nothing left to say, so it counts as none.
		if err == pgx.ErrNoRows || latest.state == "joined" || (req.Msg.GetAgain() && latest.state == "canceled") {
			// The new request has a new id, so a late decision on the earlier one cannot reach it.
			if _, err := tx.Exec(ctx, `
UPDATE runner_invitations SET state = 'replaced' WHERE host_key = $1 AND state <> 'replaced'`, key); err != nil {
				return err
			}
			latest, err = scanInvitation(tx.QueryRow(ctx, `
INSERT INTO runner_invitations (id, host_key, host_name, state, requested_at)
VALUES ($1, $2, $3, 'open', clock_timestamp()) RETURNING `+invitationColumns, id, key, name))
			if err != nil {
				return err
			}
			if err := recordInvitationChange(tx); err != nil {
				return err
			}
		}
		reply = &lgtmv1.RequestRunnerInvitationResponse{Invitation: latest.project()}
		return nil
	})
	if err != nil {
		return nil, recordError(err)
	}
	return connect.NewResponse(reply), nil
}

// ListRunnerInvitations returns the current request of each computer that is open or canceled. A
// computer that is a machine has none.
func (s *Service) ListRunnerInvitations(ctx context.Context, _ *connect.Request[lgtmv1.ListRunnerInvitationsRequest]) (*connect.Response[lgtmv1.ListRunnerInvitationsResponse], error) {
	reply := &lgtmv1.ListRunnerInvitationsResponse{}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `
SELECT `+invitationColumns+` FROM runner_invitations AS i
WHERE state IN ('open', 'canceled') AND NOT EXISTS (SELECT 1 FROM machines WHERE machines.host_key = i.host_key)
ORDER BY requested_at, id`)
		if err != nil {
			return err
		}
		found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (invitation, error) { return scanInvitation(row) })
		reply.Invitations = nil
		for _, i := range found {
			reply.Invitations = append(reply.Invitations, i.project())
		}
		return err
	})
	if err != nil {
		return nil, recordError(err)
	}
	return connect.NewResponse(reply), nil
}

// lockInvitation locks the computer of a request, and then the request.
func lockInvitation(ctx context.Context, tx *store.Tx, id string) (invitation, error) {
	var hostKey []byte
	err := tx.QueryRow(ctx, `SELECT host_key FROM runner_invitations WHERE id = $1`, id).Scan(&hostKey)
	if err == pgx.ErrNoRows {
		return invitation{}, errNoInvitation
	}
	if err != nil {
		return invitation{}, err
	}
	if err := lockHost(ctx, tx, hostKey); err != nil {
		return invitation{}, err
	}
	i, err := scanInvitation(tx.QueryRow(ctx, `SELECT `+invitationColumns+` FROM runner_invitations WHERE id = $1 FOR UPDATE`, id))
	if err == pgx.ErrNoRows {
		return invitation{}, errNoInvitation
	}
	return i, err
}

// ApproveRunnerInvitation makes the token with which the computer joins as an approved machine.
func (s *Service) ApproveRunnerInvitation(ctx context.Context, req *connect.Request[lgtmv1.ApproveRunnerInvitationRequest]) (*connect.Response[lgtmv1.ApproveRunnerInvitationResponse], error) {
	if _, present := req.Header()[http.CanonicalHeaderKey(store.RequestKeyHeader)]; present {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("This call does not accept a request key."))
	}
	name, err := NormalizeName(req.Msg.GetName())
	if err != nil {
		return nil, recordError(err)
	}
	if !req.Msg.GetRunsAgents() && !req.Msg.GetRunsTests() && !req.Msg.GetRunsPreviews() {
		return nil, recordError(ErrNoRole)
	}
	token, err := s.createInvitation(ctx, nil, false, func(ctx context.Context, tx *store.Tx, tokenID string) error {
		i, err := lockInvitation(ctx, tx, req.Msg.GetId())
		if err != nil {
			return err
		}
		machine, _, err := hostMachine(ctx, tx, i.hostKey)
		if err != nil {
			return err
		}
		if i.state == "joined" || machine != "" {
			return errInvitationJoined
		}
		if i.state != "open" {
			return errInvitationEnded
		}
		var taken bool
		if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM machines WHERE approval = 'approved' AND lower(name) = lower($1))`, name).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return ErrNameTaken
		}
		if i.tokenID != "" {
			if _, err := s.tokens.Revoke(ctx, tx, i.tokenID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
UPDATE runner_invitations SET token_id = $2, name = $3, runs_agents = $4, runs_tests = $5, runs_previews = $6 WHERE id = $1`,
			i.id, tokenID, name, req.Msg.GetRunsAgents(), req.Msg.GetRunsTests(), req.Msg.GetRunsPreviews())
		return err
	})
	if err != nil {
		return nil, recordError(err)
	}
	reply := connect.NewResponse(&lgtmv1.ApproveRunnerInvitationResponse{
		Token: token.Text, ExpiresAt: timestamppb.New(token.ExpiresAt), Address: token.Address,
	})
	reply.Header().Set("Cache-Control", "no-store")
	return reply, nil
}

// CancelRunnerInvitation ends an open request together with its token, and keeps the canceled request.
func (s *Service) CancelRunnerInvitation(ctx context.Context, req *connect.Request[lgtmv1.CancelRunnerInvitationRequest]) (*connect.Response[lgtmv1.CancelRunnerInvitationResponse], error) {
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		i, err := lockInvitation(ctx, tx, req.Msg.GetId())
		if err != nil || i.state == "canceled" || i.state == "replaced" {
			return err
		}
		if i.state == "joined" {
			return errInvitationJoined
		}
		if i.tokenID != "" {
			if _, err := s.tokens.Revoke(ctx, tx, i.tokenID); err != nil {
				return err
			}
		}
		return endInvitation(ctx, tx, i.id)
	})
	if err != nil {
		return nil, recordError(err)
	}
	return connect.NewResponse(&lgtmv1.CancelRunnerInvitationResponse{}), nil
}

func endInvitation(ctx context.Context, tx *store.Tx, id string) error {
	if _, err := tx.Exec(ctx, `
UPDATE runner_invitations SET state = 'canceled', canceled_at = clock_timestamp() WHERE id = $1`, id); err != nil {
		return err
	}
	return recordInvitationChange(tx)
}

// checkInvited refuses the token of an approved request on every computer but the one that asked,
// and there once that computer is a machine. The identity of a computer is a hint that a runner
// reports about itself. The token's secret is the proof, and this check keeps an approval from
// reaching another computer by mistake. An ordinary token has no request and passes.
func checkInvited(ctx context.Context, tx *store.Tx, tokenID string, hostKey []byte, machine string) error {
	var asked []byte
	err := tx.QueryRow(ctx, `SELECT host_key FROM runner_invitations WHERE token_id = $1`, tokenID).Scan(&asked)
	switch {
	case err == pgx.ErrNoRows:
		return nil
	case err != nil:
		return err
	case !bytes.Equal(asked, hostKey):
		return ErrWrongComputer
	case machine != "":
		return ErrHostJoined
	}
	return nil
}

// supersedeInvited ends the open request of a computer that joined with an ordinary token, together
// with the request's token. The request then belongs to that machine.
func (t *Tokens) supersedeInvited(ctx context.Context, tx *store.Tx, machineID, tokenID string, hostKey []byte) error {
	var id, asked string
	err := tx.QueryRow(ctx, `
SELECT id, token_id FROM runner_invitations WHERE host_key = $1 AND state = 'open' AND token_id <> $2`, hostKey, tokenID).
		Scan(&id, &asked)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if asked != "" {
		if _, err := t.Revoke(ctx, tx, asked); err != nil {
			return err
		}
	}
	return joinInvitation(ctx, tx, id, machineID)
}

func joinInvitation(ctx context.Context, tx *store.Tx, id, machineID string) error {
	if _, err := tx.Exec(ctx, `UPDATE runner_invitations SET state = 'joined', machine_id = $2 WHERE id = $1`, id, machineID); err != nil {
		return err
	}
	return recordInvitationChange(tx)
}

// admitInvited approves the machine that joined with the token of an approved request. The owner
// decided on the request already, so the machine never waits.
func (r *Registry) admitInvited(ctx context.Context, tx *store.Tx, machineID, tokenID string) error {
	var id, name string
	var runsAgents, runsTests, runsPreviews bool
	err := tx.QueryRow(ctx, `
SELECT id, name, runs_agents, runs_tests, runs_previews FROM runner_invitations WHERE token_id = $1 AND state = 'open'`, tokenID).
		Scan(&id, &name, &runsAgents, &runsTests, &runsPreviews)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if err := joinInvitation(ctx, tx, id, machineID); err != nil {
		return err
	}
	if _, err := r.SetRoles(ctx, tx, machineID, runsAgents, runsTests, runsPreviews, 0); err != nil {
		return err
	}
	return r.SetApproved(ctx, tx, machineID, name)
}

// cancelInvited keeps the removal of a machine as a canceled request, so that the desktop of that
// computer does not ask for it again by itself.
func cancelInvited(ctx context.Context, tx *store.Tx, machineID string) error {
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM runner_invitations WHERE machine_id = $1 AND state = 'joined'`, machineID).Scan(&id)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return endInvitation(ctx, tx, id)
}

func recordInvitationChange(tx *store.Tx) error {
	return tx.RecordOnce(store.ChangeRef{Topic: "machines", Key: machinesRefreshKey, Change: store.Saved})
}
