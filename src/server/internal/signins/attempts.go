package signins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// The attempts of a sign-in on one machine. Stage 2, part 6, rules 50 to 58 for the terminal method
// of Claude Code (rules 63, 64 and 74), for a login folder (rules 66 to 68), and for the device
// sign-in of Codex (rules 52 to 58 and 65, sprint B).
//
// The owner starts an attempt for one sign-in and one machine. The server stores the attempt and
// sends BeginSignIn. The machine relays the masked output of its sign-in program as SignInOutput,
// takes the owner's keys as SignInInput, stores the result with PutSignIn and the attempt, and
// reports the end as SignInFinished. The output of an attempt is kept in the server's memory only,
// at most 64 KiB, and never logged or stored. The watch shows the latest attempt of a sign-in for
// one hour after it ends.
//
// A device sign-in relays no output. Its machine reports the vendor's address and a one-time code
// as SignInCode, which the watch shows while the attempt waits for the owner, and which the table
// forgets when the attempt ends.

const (
	// attemptLifetime is how long an attempt and its BeginSignIn live (rule 51).
	attemptLifetime = 15 * time.Minute
	// attemptCommandLifetime is how long a SignInInput or a CancelSignIn lives.
	attemptCommandLifetime = 2 * time.Minute
	// attemptShown is how long the watch shows an attempt after it ended.
	attemptShown = time.Hour
	// followRecheck is how often a follower reads the attempt's state when no output arrives.
	followRecheck = 2 * time.Second
)

// The states of an attempt as the table stores them.
const (
	attemptStarting  = "starting"
	attemptWaiting   = "waiting_for_owner"
	attemptSignedIn  = "signed_in"
	attemptExpired   = "expired"
	attemptCancelled = "cancelled"
	attemptFailed    = "failed"
)

// The methods of an attempt as the table stores them.
const (
	methodRegistry       = "registry"
	methodTerminal       = "terminal"
	methodExistingFolder = "existing_folder"
	methodDeviceCode     = "device_code"
)

// The refusals of the attempt calls. None of them repeats a value of the request.
var (
	errInvalidAttempt = errors.New("The attempt identifier is invalid.")
	errInvalidMethod  = errors.New("The sign-in method is invalid.")
	errInvalidFolder  = errors.New("The login folder must be an absolute clean path of at most 8,192 bytes.")
	errInvalidInput   = errors.New("The sign-in input or terminal size is invalid.")
	errUnauthorized   = errors.New("Sign in to continue.")
	errFollowStopping = errors.New("The server is stopping.")
	errClaudeFolder   = store.NewDomainError("Claude Code cannot use an existing login folder. Sign in from the terminal instead.")
	errMethodLater    = store.NewDomainError("This harness cannot sign in on a machine with that method.")
	errNotInstalled   = store.NewDomainError("The harness is not installed on the machine.")
	errOffline        = store.NewDomainError("The machine is offline.")
	errAttemptOpen    = store.NewDomainError("The sign-in already has a waiting attempt.")
	errUnknownAttempt = store.NewDomainError("The attempt does not exist.")
	errAttemptEnded   = store.NewDomainError("The attempt has ended.")
	errNoTerminal     = store.NewDomainError("The attempt has no terminal.")
)

// attemptError maps the refusals of the attempts to a code, or returns nil for any other error.
func attemptError(err error) error {
	switch {
	case errors.Is(err, errClaudeFolder):
		return connect.NewError(connect.CodeFailedPrecondition, errClaudeFolder)
	case errors.Is(err, errMethodLater):
		return connect.NewError(connect.CodeFailedPrecondition, errMethodLater)
	case errors.Is(err, errNotInstalled):
		return connect.NewError(connect.CodeFailedPrecondition, errNotInstalled)
	case errors.Is(err, errOffline):
		return connect.NewError(connect.CodeFailedPrecondition, errOffline)
	case errors.Is(err, errAttemptOpen):
		return connect.NewError(connect.CodeAlreadyExists, errAttemptOpen)
	case errors.Is(err, errUnknownAttempt):
		return connect.NewError(connect.CodeNotFound, errUnknownAttempt)
	case errors.Is(err, errAttemptEnded):
		return connect.NewError(connect.CodeFailedPrecondition, errAttemptEnded)
	case errors.Is(err, errNoTerminal):
		return connect.NewError(connect.CodeFailedPrecondition, errNoTerminal)
	}
	return nil
}

// attempt is one row of sign_in_attempts. Open is true while the attempt neither ended nor
// passed its expiry.
type attempt struct {
	reauthRevision                                  int64
	id, signInID, machineID, harness, method, state string
	stored                                          bool
	startedAt                                       time.Time
	expiresAt                                       time.Time
	endedAt                                         *time.Time
	open                                            bool
	// verificationURL and userCode are the code of a device sign-in while the attempt has not ended.
	verificationURL, userCode *string
	errorMessage              string
}

const attemptColumns = `id, sign_in_id, machine_id, method, state, stored, expires_at, ended_at,
	    ended_at IS NULL AND expires_at > clock_timestamp(), verification_url, user_code, error_message, started_at,
	    (SELECT harness FROM sign_ins WHERE id = sign_in_id), reauth_revision`

func scanAttempt(row interface{ Scan(...any) error }) (attempt, error) {
	var a attempt
	err := row.Scan(&a.id, &a.signInID, &a.machineID, &a.method, &a.state, &a.stored, &a.expiresAt, &a.endedAt, &a.open,
		&a.verificationURL, &a.userCode, &a.errorMessage, &a.startedAt, &a.harness, &a.reauthRevision)
	return a, err
}

// readAttempt reads an attempt without a lock, or reports errUnknownAttempt.
func readAttempt(ctx context.Context, q machines.Querier, id string) (attempt, error) {
	a, err := scanAttempt(q.QueryRow(ctx, `SELECT `+attemptColumns+` FROM sign_in_attempts WHERE id = $1`, id))
	if isNoRows(err) {
		return attempt{}, errUnknownAttempt
	}
	return a, err
}

// lockAttempt reads and locks an attempt until the write ends, or reports errUnknownAttempt.
func lockAttempt(ctx context.Context, tx *store.Tx, id string) (attempt, error) {
	a, err := scanAttempt(tx.QueryRow(ctx, `SELECT `+attemptColumns+` FROM sign_in_attempts WHERE id = $1 FOR UPDATE`, id))
	if isNoRows(err) {
		return attempt{}, errUnknownAttempt
	}
	return a, err
}

// endAttempt ends an open attempt in a final state, forgets the code of a device sign-in, and
// records the change of its sign-in. An attempt that already ended keeps its end.
func (s *Service) endAttempt(ctx context.Context, tx *store.Tx, a attempt, state, message, refusalRule string) error {
	tag, err := tx.Exec(ctx, `
UPDATE sign_in_attempts SET state = $2, ended_at = clock_timestamp(), verification_url = NULL, user_code = NULL, error_message = $3
WHERE id = $1 AND ended_at IS NULL`, a.id, state, message)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if err := recordChange(tx, a.signInID, store.Saved); err != nil {
		return err
	}
	tx.AfterCommit(func() { s.logAttemptOutcome(a, state, refusalRule) })
	return nil
}

func (s *Service) logAttemptOutcome(a attempt, state, refusalRule string) {
	if _, loaded := s.loggedAttempts.LoadOrStore(a.id, struct{}{}); loaded {
		return
	}
	outcome := "refused"
	switch state {
	case attemptSignedIn:
		outcome = "signed_in"
	case attemptExpired:
		outcome = "timed_out"
	case attemptCancelled:
		outcome = "cancelled"
	}
	s.logger.Info("sign_in_attempt_ended",
		"attempt_id", a.id,
		"sign_in_id", a.signInID,
		"harness", a.harness,
		"method", a.method,
		"outcome", outcome,
		"refusal_rule", refusalRule,
		"duration_ms", time.Since(a.startedAt).Milliseconds())
}

// SweepExpiredAttempts ends attempts whose runners never reported SignInFinished. The row change,
// feed entry and post-commit outcome record therefore describe the same committed end.
func (s *Service) SweepExpiredAttempts(ctx context.Context) (int, error) {
	ended := 0
	for {
		batchEnded := 0
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			rows, err := tx.Query(ctx, `SELECT `+attemptColumns+` FROM sign_in_attempts
WHERE ended_at IS NULL AND expires_at <= clock_timestamp()
ORDER BY expires_at, id LIMIT $1 FOR UPDATE`, store.MaxWriteChanges)
			if err != nil {
				return err
			}
			var expired []attempt
			for rows.Next() {
				a, err := scanAttempt(rows)
				if err != nil {
					rows.Close()
					return err
				}
				expired = append(expired, a)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			for _, a := range expired {
				if err := s.endAttempt(ctx, tx, a, attemptExpired, "", ""); err != nil {
					return err
				}
				aID := a.id
				tx.AfterCommit(func() { s.outputs.end(aID) })
				batchEnded++
			}
			return nil
		})
		if err != nil {
			return ended, err
		}
		ended += batchEnded
		if batchEnded < store.MaxWriteChanges {
			return ended, nil
		}
	}
}

// RunExpirySweep checks at startup and once a minute until the server stops.
func (s *Service) RunExpirySweep(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := s.reconcileRegistryAccounts(ctx); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		if _, err := s.SweepExpiredAttempts(ctx); err != nil && ctx.Err() == nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// publicAttemptState is the state that the website sees. An attempt that passed its expiry without
// an end shows as expired.
func publicAttemptState(a attempt) lgtmv1.SignInAttemptState {
	state := a.state
	if a.endedAt == nil && !a.open {
		state = attemptExpired
	}
	switch state {
	case attemptStarting:
		return lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_STARTING
	case attemptWaiting:
		return lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_WAITING_FOR_OWNER
	case attemptSignedIn:
		return lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_SIGNED_IN
	case attemptExpired:
		return lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_EXPIRED
	case attemptCancelled:
		return lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_CANCELLED
	default:
		return lgtmv1.SignInAttemptState_SIGN_IN_ATTEMPT_STATE_FAILED
	}
}

// publicAttempt projects an attempt. The code of a device sign-in shows only while the attempt is
// open.
func publicAttempt(a attempt) *lgtmv1.SignInAttempt {
	shown := &lgtmv1.SignInAttempt{
		Id: a.id, RunnerId: a.machineID, State: publicAttemptState(a), ExpiresAt: timestamppb.New(a.expiresAt), ErrorMessage: a.errorMessage,
	}
	if a.open && a.verificationURL != nil && a.userCode != nil {
		shown.VerificationUrl, shown.UserCode = proto.String(*a.verificationURL), proto.String(*a.userCode)
	}
	return shown
}

// readShownAttempts returns the latest attempt of each sign-in, or of onlyID, that is open or ended
// within the last hour.
func readShownAttempts(ctx context.Context, q machines.Querier, onlyID string) (map[string]attempt, error) {
	rows, err := q.Query(ctx, `
SELECT DISTINCT ON (sign_in_id) `+attemptColumns+` FROM sign_in_attempts
WHERE ($1 = '' OR sign_in_id = $1) AND (ended_at IS NULL OR ended_at > clock_timestamp() - $2::interval)
ORDER BY sign_in_id, started_at DESC, id`, onlyID, pgtype.Interval{Microseconds: attemptShown.Microseconds(), Valid: true})
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	shown := map[string]attempt{}
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			return nil, err
		}
		shown[a.signInID] = a
	}
	return shown, rows.Err()
}

// StartMachineSignIn starts an attempt of a sign-in on one online machine that has the harness. A
// Claude Code sign-in runs its own sign-in program in a terminal; a Codex sign-in runs the device
// sign-in of the pinned app-server (rules 52 and 65). Codex and Antigravity may take the sign-in
// that a login folder holds (rule 66). A second waiting attempt gets `already_exists`.
func (s *Service) StartMachineSignIn(ctx context.Context, req *connect.Request[lgtmv1.StartMachineSignInRequest]) (*connect.Response[lgtmv1.StartMachineSignInResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	id, machineID := msg.GetSignInId(), msg.GetRunnerId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	if !lowerUUID.MatchString(machineID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidMachine)
	}
	var method string
	switch msg.GetMethod() {
	case lgtmv1.SignInMethod_SIGN_IN_METHOD_TERMINAL:
		if msg.LoginFolder != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidFolder)
		}
		method = methodTerminal
	case lgtmv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER:
		if msg.LoginFolder != nil && !link.ValidLoginFolder(msg.GetLoginFolder()) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidFolder)
		}
		method = methodExistingFolder
	case lgtmv1.SignInMethod_SIGN_IN_METHOD_REGISTRY:
		if msg.LoginFolder != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidFolder)
		}
		method = methodRegistry
	case lgtmv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE:
		if msg.LoginFolder != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidFolder)
		}
		method = methodDeviceCode
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidMethod)
	}
	if s.commands == nil || s.registry == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part sends commands to machines."))
	}
	attemptID, err := store.NewID()
	if err != nil {
		return nil, publicError(err)
	}
	write := receipt(key, lgtmv1connect.SignInServiceStartMachineSignInProcedure, id, machineID, method,
		optionalText(msg.LoginFolder))
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		// The machine first and the sign-in second, in the order of the link's write of PutSignIn.
		machine, err := s.registry.Lock(ctx, tx, machineID)
		if errors.Is(err, machines.ErrNoMachine) || (err == nil && machine.Approval != machines.ApprovalApproved) {
			return nil, errNoMachine
		}
		if err != nil {
			return nil, err
		}
		if !machine.RunsAgents {
			return nil, errNotUsable
		}
		r, err := lockRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if r.harness == HarnessClaude && method == methodExistingFolder {
			return nil, errClaudeFolder
		}
		if ((method == methodRegistry) != (r.registryID != "")) || r.kind != subscriptionKind || !methodOffered(r.harness, method) {
			return nil, errMethodLater
		}
		if !r.enabled {
			return nil, errTurnedOff
		}
		installed, err := installedMachines(ctx, tx, r.harness)
		if err != nil {
			return nil, err
		}
		if method != methodRegistry && !slices.Contains(installed, machineID) {
			return nil, errNotInstalled
		}
		presence, err := s.commands.Presence(ctx, tx, []string{machineID})
		if err != nil {
			return nil, err
		}
		if !presence[machineID].Held {
			return nil, errOffline
		}
		// An attempt that passed its expiry without an end ends now, so that it no longer blocks.
		expired, err := scanAttempt(tx.QueryRow(ctx, `SELECT `+attemptColumns+` FROM sign_in_attempts
WHERE sign_in_id = $1 AND ended_at IS NULL AND expires_at <= clock_timestamp() FOR UPDATE`, id))
		if err != nil && !isNoRows(err) {
			return nil, err
		}
		if err == nil {
			if err := s.endAttempt(ctx, tx, expired, attemptExpired, "", ""); err != nil {
				return nil, err
			}
		}
		var open bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_in_attempts WHERE sign_in_id = $1 AND ended_at IS NULL)`,
			id).Scan(&open); err != nil {
			return nil, err
		}
		if open {
			return nil, errAttemptOpen
		}
		// The watch shows only the latest attempt of a sign-in.
		if _, err := tx.Exec(ctx, `DELETE FROM sign_in_attempts WHERE sign_in_id = $1`, id); err != nil {
			return nil, err
		}
		var reauthRevision int64
		if method == methodRegistry && r.documentRevision > 0 {
			m, found, err := readMachineRow(ctx, tx, id, machineID)
			if err != nil {
				return nil, err
			}
			if found && m.state == "refused" && m.sessionRevision == r.documentRevision &&
				m.checkFailure == lgtmv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED {
				reauthRevision = r.documentRevision
			}
		}
		lifetime := pgtype.Interval{Microseconds: attemptLifetime.Microseconds(), Valid: true}
		if _, err := tx.Exec(ctx, `
INSERT INTO sign_in_attempts (id, sign_in_id, machine_id, method, state, started_at, expires_at, reauth_revision)
VALUES ($1, $2, $3, $4, 'starting', clock_timestamp(), clock_timestamp() + $5::interval, $6)`,
			attemptID, id, machineID, method, lifetime, reauthRevision); err != nil {
			return nil, err
		}
		linkMethod := linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL
		switch method {
		case methodRegistry:
			linkMethod = linkv1.SignInMethod_SIGN_IN_METHOD_REGISTRY
		case methodExistingFolder:
			linkMethod = linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER
		case methodDeviceCode:
			linkMethod = linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE
		}
		launcher := r.harness
		if method == methodRegistry {
			launcher = r.registryID
		}
		command := &linkv1.Command{Action: &linkv1.Command_BeginSignIn{BeginSignIn: &linkv1.BeginSignIn{
			AttemptId: attemptID, SignInId: id, Harness: launcher, Method: linkMethod, LoginFolder: msg.LoginFolder, RestoreExisting: method == methodRegistry && r.documentRevision > 0 && reauthRevision == 0,
		}}}
		if _, err := s.commands.EnqueueCommand(ctx, tx, machineID, command, attemptLifetime); err != nil {
			return nil, err
		}
		if err := recordChange(tx, id, store.Saved); err != nil {
			return nil, err
		}
		a, err := readAttempt(ctx, tx, attemptID)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&lgtmv1.StartMachineSignInResponse{Attempt: publicAttempt(a)})
	})
	if err != nil {
		return nil, s.attemptPublicError(err)
	}
	response := &lgtmv1.StartMachineSignInResponse{}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(err)
	}
	s.outputs.open(response.GetAttempt().GetId())
	return connect.NewResponse(response), nil
}

// methodOffered reports which harnesses use each machine sign-in method.
func methodOffered(harness, method string) bool {
	switch method {
	case methodRegistry:
		return registryhome.ValidID(harness)
	case methodExistingFolder:
		return harness == HarnessCodex || harness == HarnessAntigravity
	case methodTerminal:
		return harness == HarnessClaude || harness == HarnessAntigravity || harness == HarnessCursor
	case methodDeviceCode:
		return harness == HarnessCodex
	}
	return false
}

// CancelMachineSignIn ends an open attempt at once and tells its machine to end the program. An
// attempt that has ended stays as it is.
func (s *Service) CancelMachineSignIn(ctx context.Context, req *connect.Request[lgtmv1.CancelMachineSignInRequest]) (*connect.Response[lgtmv1.CancelMachineSignInResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	attemptID := req.Msg.GetAttemptId()
	if !lowerUUID.MatchString(attemptID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidAttempt)
	}
	if s.commands == nil || s.registry == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part sends commands to machines."))
	}
	write := receipt(key, lgtmv1connect.SignInServiceCancelMachineSignInProcedure, attemptID)
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		current, err := readAttempt(ctx, tx, attemptID)
		if err != nil {
			return nil, err
		}
		if _, err := s.registry.Lock(ctx, tx, current.machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
			return nil, err
		}
		a, err := lockAttempt(ctx, tx, attemptID)
		if err != nil {
			return nil, err
		}
		// After storage, cancellation cannot undo a credential replacement.
		// Let the machine report completion. SignOut remains a separate action.
		if a.endedAt != nil || a.stored {
			return []byte{}, nil
		}
		return []byte{}, s.cancelAttempt(ctx, tx, a)
	})
	if err != nil {
		return nil, s.attemptPublicError(err)
	}
	return connect.NewResponse(&lgtmv1.CancelMachineSignInResponse{}), nil
}

// The caller holds the machine and attempt locks. Retire queued starts and input
// before asking the runner to stop any program that already received its start.
func (s *Service) cancelAttempt(ctx context.Context, tx *store.Tx, a attempt) error {
	if err := s.endAttempt(ctx, tx, a, attemptCancelled, "", ""); err != nil {
		return err
	}
	tx.AfterCommit(func() { s.outputs.end(a.id) })
	if err := removeAttemptCommands(ctx, tx, a); err != nil {
		return err
	}
	if !a.open || s.commands == nil {
		return nil
	}
	command := &linkv1.Command{Action: &linkv1.Command_CancelSignIn{CancelSignIn: &linkv1.CancelSignIn{AttemptId: a.id}}}
	_, err := s.commands.EnqueueCommand(ctx, tx, a.machineID, command, attemptCommandLifetime)
	return err
}

// Only the command payload identifies the attempt. A staged result already
// prevents dispatch and must settle in the link's event order.
func removeAttemptCommands(ctx context.Context, tx *store.Tx, a attempt) error {
	rows, err := tx.Query(ctx, `SELECT id, payload FROM link_commands
WHERE machine_id = $1 AND action IN ('begin_sign_in', 'sign_in_input')
  AND outcome IS NULL AND staged_outcome IS NULL`, a.machineID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		var payload []byte
		if err := rows.Scan(&id, &payload); err != nil {
			return err
		}
		var cmd linkv1.Command
		if err := proto.Unmarshal(payload, &cmd); err != nil {
			// An unreadable command cannot dispatch or identify this attempt.
			continue
		}
		if cmd.GetBeginSignIn().GetAttemptId() == a.id || cmd.GetSignInInput().GetAttemptId() == a.id {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil || len(ids) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE link_commands SET outcome = 'removed', finished_at = clock_timestamp(), payload = NULL
WHERE id = ANY($1) AND outcome IS NULL AND staged_outcome IS NULL`, ids)
	return err
}

// SendSignInInput sends the owner's keys to the program of an open attempt of the terminal method.
// The input travels as a command, whose payload goes when the command settles. Its receipt keeps a
// digest of the bytes, never the bytes.
func (s *Service) SendSignInInput(ctx context.Context, req *connect.Request[lgtmv1.SendSignInInputRequest]) (*connect.Response[lgtmv1.SendSignInInputResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	attemptID := msg.GetAttemptId()
	if !lowerUUID.MatchString(attemptID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidAttempt)
	}
	if msg.GetSequence() == 0 || !link.ValidSignInInput(msg.GetData(), msg.GetCols(), msg.GetRows(), msg.GetAuthorizationCode(), msg.GetRegistryChoice()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidInput)
	}
	if s.commands == nil || s.registry == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part sends commands to machines."))
	}
	digest := sha256.Sum256(msg.GetData())
	fields := []string{attemptID,
		strconv.FormatUint(msg.GetSequence(), 10), hex.EncodeToString(digest[:]),
		strconv.FormatUint(uint64(msg.GetCols()), 10), strconv.FormatUint(uint64(msg.GetRows()), 10), strconv.FormatBool(msg.GetAuthorizationCode())}
	if choice := msg.GetRegistryChoice(); choice != 0 {
		fields = append(fields, strconv.FormatUint(uint64(choice), 10))
	}
	write := receipt(key, lgtmv1connect.SignInServiceSendSignInInputProcedure, fields...)
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		current, err := readAttempt(ctx, tx, attemptID)
		if err != nil {
			return nil, err
		}
		if _, err := s.registry.Lock(ctx, tx, current.machineID); err != nil {
			if errors.Is(err, machines.ErrNoMachine) {
				return nil, errAttemptEnded
			}
			return nil, err
		}
		a, err := lockAttempt(ctx, tx, attemptID)
		if err != nil {
			return nil, err
		}
		if (a.method != methodTerminal && a.method != methodRegistry) || (msg.GetRegistryChoice() != 0 && a.method != methodRegistry) {
			return nil, errNoTerminal
		}
		if !a.open {
			return nil, errAttemptEnded
		}
		command := &linkv1.Command{Action: &linkv1.Command_SignInInput{SignInInput: &linkv1.SignInInput{
			AttemptId: attemptID, Sequence: msg.GetSequence(), Data: bytes.Clone(msg.GetData()),
			Cols: msg.GetCols(), Rows: msg.GetRows(), AuthorizationCode: msg.GetAuthorizationCode(), RegistryChoice: msg.GetRegistryChoice(),
		}}}
		if _, err := s.commands.EnqueueCommand(ctx, tx, a.machineID, command, attemptCommandLifetime); err != nil {
			return nil, err
		}
		return []byte{}, nil
	})
	if err != nil {
		return nil, s.attemptPublicError(err)
	}
	return connect.NewResponse(&lgtmv1.SendSignInInputResponse{}), nil
}

// FollowSignInOutput sends the masked output of an attempt from its start, then each new piece,
// until the attempt ends. Ended attempts replay no output. The output lives in memory only, so
// a follower after a restart of the server sees what arrived since.
func (s *Service) FollowSignInOutput(ctx context.Context, req *connect.Request[lgtmv1.FollowSignInOutputRequest], stream *connect.ServerStream[lgtmv1.FollowSignInOutputResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)
	verifier, ok := api.SessionVerifier(ctx)
	if !ok || s.sessions == nil {
		return connect.NewError(connect.CodeUnauthenticated, errUnauthorized)
	}
	attemptID := req.Msg.GetAttemptId()
	if !lowerUUID.MatchString(attemptID) {
		return connect.NewError(connect.CodeInvalidArgument, errInvalidAttempt)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return connect.NewError(connect.CodeUnavailable, errFollowStopping)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errFollowStopping) })
		defer stop()
	}
	readOpen := func() (bool, error) {
		var open bool
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			a, err := readAttempt(ctx, tx, attemptID)
			open = err == nil && a.open && a.endedAt == nil
			return err
		})
		return open, err
	}
	open, err := readOpen()
	if err != nil {
		return s.attemptPublicError(err)
	}
	if !open {
		s.outputs.end(attemptID)
		return nil
	}
	s.outputs.open(attemptID)
	sent := 0
	ticks := time.NewTicker(followRecheck)
	defer ticks.Stop()
	for {
		if !open {
			s.outputs.end(attemptID)
			return nil
		}
		pieces, wake := s.outputs.since(attemptID, sent)
		if len(pieces) > 0 {
			if err := s.sessions.Check(ctx, verifier); err != nil {
				return connect.NewError(connect.CodeUnauthenticated, errUnauthorized)
			}
			for _, p := range pieces {
				response := &lgtmv1.FollowSignInOutputResponse{Offset: p.offset, Data: p.data, AuthorizationUrl: p.authorizationURL, AuthMethods: p.methods}
				if err := transport.Send(ctx, func() error { return stream.Send(response) }); err != nil {
					return followError(ctx, err)
				}
			}
			sent += len(pieces)
			continue
		}
		if !open {
			return nil
		}
		select {
		case <-ctx.Done():
			return followError(ctx, ctx.Err())
		case <-wake:
		case <-ticks.C:
		}
		if open, err = readOpen(); err != nil {
			return followError(ctx, err)
		}
	}
}

func followError(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), errFollowStopping) {
		return connect.NewError(connect.CodeUnavailable, errFollowStopping)
	}
	if ctx.Err() != nil {
		return connect.NewError(connect.CodeCanceled, errors.New("The request ended."))
	}
	return publicError(err)
}

// attemptPublicError maps a failure of an attempt call to a code and a fixed sentence.
func (s *Service) attemptPublicError(err error) error {
	if mapped := attemptError(err); mapped != nil {
		return mapped
	}
	return publicError(err)
}

// SettleBeginSignIn follows the settlement of a BeginSignIn. Done means that the attempt began and
// waits for the owner. Any other outcome ends an attempt that has not ended: an expired command as
// expired, and every other outcome as failed. It runs in the link's write.
func (s *Service) SettleBeginSignIn(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	begin := settlement.Command.GetBeginSignIn()
	if begin == nil {
		return nil
	}
	a, err := lockAttempt(ctx, tx, begin.GetAttemptId())
	if errors.Is(err, errUnknownAttempt) || (err == nil && (a.endedAt != nil || a.machineID != settlement.MachineID)) {
		return nil
	}
	if err != nil {
		return err
	}
	switch settlement.Outcome {
	case link.OutcomeDone:
		if a.state != attemptStarting {
			return nil
		}
		lifetime := pgtype.Interval{Microseconds: attemptLifetime.Microseconds(), Valid: true}
		if _, err := tx.Exec(ctx, `UPDATE sign_in_attempts
SET state = 'waiting_for_owner', expires_at = clock_timestamp() + $2::interval WHERE id = $1`, a.id, lifetime); err != nil {
			return err
		}
		return recordChange(tx, a.signInID, store.Saved)
	case link.OutcomeExpired:
		s.outputs.end(a.id)
		return s.endAttempt(ctx, tx, a, attemptExpired, "", "")
	default:
		s.outputs.end(a.id)
		return s.endAttempt(ctx, tx, a, attemptFailed, "", "")
	}
}

// ApplySignInOutput keeps a masked piece of an attempt's output in memory for its followers. A
// piece of an attempt that this machine does not hold is dropped. It runs in the link's write; a
// piece that a retried write applies again replaces itself.
func (s *Service) ApplySignInOutput(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	output := event.GetSignInOutput()
	a, err := readAttempt(ctx, tx, output.GetAttemptId())
	if errors.Is(err, errUnknownAttempt) || (err == nil && (a.machineID != machineID || !a.open)) {
		return nil
	}
	if err != nil {
		return err
	}
	s.outputs.put(a.id, output.GetOffset(), output.GetData(), output.GetAuthorizationUrl(), output.GetAuthMethods()...)
	return nil
}

// ApplySignInCode shows the vendor's address and one-time code of an open device sign-in of this
// machine (rule 54). The attempt waits for the owner from then on, also before its BeginSignIn
// settles. A code that expires before the attempt brings the attempt's expiry forward; a later
// code never extends it. A code of an attempt that ended, of another machine, or of another method
// is dropped. It runs in the link's write; a code that a retried write applies again is the same.
func (s *Service) ApplySignInCode(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	reported := event.GetSignInCode()
	a, err := lockAttempt(ctx, tx, reported.GetAttemptId())
	if errors.Is(err, errUnknownAttempt) ||
		(err == nil && (a.machineID != machineID || a.method != methodDeviceCode || !a.open)) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE sign_in_attempts
SET state = 'waiting_for_owner', verification_url = $2, user_code = $3, expires_at = least(expires_at, $4)
WHERE id = $1`, a.id, reported.GetVerificationUrl(), reported.GetUserCode(), reported.GetExpiresAt().AsTime()); err != nil {
		return err
	}
	return recordChange(tx, a.signInID, store.Saved)
}

// ApplySignInFinished ends an attempt with the machine's outcome. Signed in counts only when the
// machine stored the sign-in with PutSignIn and this attempt; otherwise the attempt failed. A
// harness that is missing ends as failed. It runs in the link's write.
func (s *Service) ApplySignInFinished(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	finished := event.GetSignInFinished()
	a, err := lockAttempt(ctx, tx, finished.GetAttemptId())
	if errors.Is(err, errUnknownAttempt) || (err == nil && a.machineID != machineID) {
		return nil
	}
	if err != nil {
		return err
	}
	s.outputs.end(a.id)
	state := attemptFailed
	switch finished.GetOutcome() {
	case linkv1.SignInOutcome_SIGN_IN_OUTCOME_SIGNED_IN:
		if a.stored {
			state = attemptSignedIn
		}
	case linkv1.SignInOutcome_SIGN_IN_OUTCOME_EXPIRED:
		state = attemptExpired
	case linkv1.SignInOutcome_SIGN_IN_OUTCOME_CANCELLED:
		state = attemptCancelled
	}
	message := ""
	if state == attemptFailed {
		message = finished.GetErrorMessage()
	}
	return s.endAttempt(ctx, tx, a, state, message, finished.GetRefusalRule())
}

// AttemptsRunChanged ends the attempts that a machine's earlier run of its runner held: a new run
// holds none of their programs. An attempt whose BeginSignIn has not settled waits for it.
func (s *Service) AttemptsRunChanged(ctx context.Context, tx *store.Tx, change link.RunChange) error {
	if change.PreviousRunID != change.RunID && s.commands != nil {
		checkErr, err := s.reconcileRegistryMachine(ctx, tx, change.MachineID)
		if err != nil {
			return err
		}
		if checkErr != nil {
			tx.AfterCommit(func() {
				s.logger.Warn("registry_reconciliation_failed", "machine_id", change.MachineID, "error", checkErr)
			})
		}
	}
	if change.PreviousRunID == "" || change.PreviousRunID == change.RunID {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT `+attemptColumns+` FROM sign_in_attempts
WHERE machine_id = $1 AND ended_at IS NULL AND state = 'waiting_for_owner' ORDER BY id FOR UPDATE`, change.MachineID)
	if err != nil {
		return err
	}
	var held []attempt
	for rows.Next() {
		a, err := scanAttempt(rows)
		if err != nil {
			rows.Close()
			return err
		}
		held = append(held, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range held {
		s.outputs.end(a.id)
		if err := s.endAttempt(ctx, tx, a, attemptFailed, "", ""); err != nil {
			return err
		}
	}
	return nil
}

// receiveAttempt answers PutSignIn with an attempt. It runs in the link's write, which holds the
// machine's lock. The attempt must be an open attempt of this machine and of this sign-in. The
// terminal method stores a shared Claude Code token or a machine session. A login folder or Codex
// device sign-in also stores a machine session. A shared document resets checks on machines
// that are still enrolled, and on the machine whose owner just signed in.
// A machine session resets checks only on that machine. Replacing a secret refreshes living
// agents after their turns. The attempt decides the base revision.
func (s *Service) receiveAttempt(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	refused := connect.NewError(connect.CodeFailedPrecondition, errNoAttempt)
	a, err := lockAttempt(ctx, tx, req.GetAttemptId())
	if errors.Is(err, errUnknownAttempt) {
		return nil, refused
	}
	if err != nil {
		return nil, err
	}
	if a.machineID != machineID || a.signInID != req.GetSignInId() || !a.open {
		return nil, refused
	}
	descriptionMachines := []string{machineID}
	account, err := readRecord(ctx, tx, a.signInID)
	if err != nil {
		return nil, err
	}
	if a.method == methodRegistry {
		descriptionMachines, err = lockApprovedMachines(ctx, tx, "", false)
		if err != nil {
			return nil, err
		}
	} else if _, token := req.GetDocument().(*linkv1.PutSignInRequest_ClaudeToken); token || account.syncSession {
		descriptionMachines, err = s.lockDescriptionMachines(ctx, tx, "", false)
		if err != nil {
			return nil, err
		}
	}
	r, err := lockRecord(ctx, tx, a.signInID)
	if errors.Is(err, errNoSignIn) {
		return nil, refused
	}
	if err != nil {
		return nil, err
	}
	var revision int64
	if !r.enabled {
		return nil, refused
	}
	var sharedMaterial, sessionMaterial []byte
	var sharedDocument bool
	// replaced is false only for the first session of a machine, which no living agent holds.
	replaced := true
	switch document := req.GetDocument().(type) {
	case *linkv1.PutSignInRequest_VerifiedRevision:
		row, found, err := lockMachineRow(ctx, tx, r.id, machineID)
		if err != nil {
			return nil, err
		}
		if a.method != methodRegistry || a.reauthRevision != 0 || !found || r.documentRevision == 0 || uint64(r.documentRevision) != document.VerifiedRevision || row.sessionRevision != r.documentRevision {
			return nil, refused
		}
		if a.stored {
			return &linkv1.PutSignInResponse{Revision: document.VerifiedRevision, Stored: true}, nil
		}
		revision = r.documentRevision
		replaced = false
	case *linkv1.PutSignInRequest_ClaudeToken:
		if a.method != methodTerminal || r.harness != HarnessClaude {
			return nil, refused
		}
		if !validToken(document.ClaudeToken) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidDocument)
		}
		sharedMaterial = []byte(document.ClaudeToken)
		defer clear(sharedMaterial)
		s.outputs.scrub(a.id, sharedMaterial)
	case *linkv1.PutSignInRequest_SessionDocument:
		if !methodOffered(r.harness, a.method) || (a.method == methodTerminal && r.harness == HarnessClaude) {
			return nil, refused
		}
		if !r.validSessionUpload(document.SessionDocument) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidDocument)
		}
		if r.syncSession {
			if a.method == methodRegistry && r.documentRevision != a.reauthRevision && !a.stored {
				return nil, refused
			}
			if a.stored {
				if r.documentRevision == 0 {
					return nil, refused
				}
				return &linkv1.PutSignInResponse{Revision: uint64(r.documentRevision), Stored: true}, nil
			}
			sharedMaterial = document.SessionDocument
			sharedDocument = true
			replaced = r.hasToken
			break
		}
		previous, found, err := lockMachineRow(ctx, tx, r.id, machineID)
		if err != nil {
			return nil, err
		}
		if (r.harness == HarnessAntigravity || r.harness == HarnessCursor) && a.stored {
			if !found || !previous.hasSession {
				return nil, refused
			}
			return &linkv1.PutSignInResponse{Revision: uint64(previous.sessionRevision), Stored: true}, nil
		}
		// A machine that signed out keeps its revision, and its agents keep running (rule 70).
		replaced = found && previous.sessionRevision > 0
		sessionMaterial = document.SessionDocument
		if r.harness == HarnessAntigravity {
			s.outputs.scrub(a.id, sessionMaterial)
		}
		if err := tx.QueryRow(ctx, `
INSERT INTO sign_in_machines (sign_in_id, harness, machine_id, has_session, session_revision) VALUES ($1, $2, $3, true, 1)
ON CONFLICT (sign_in_id, machine_id) DO UPDATE
SET has_session = true, session_revision = sign_in_machines.session_revision + 1,
    state = 'not_checked', checked_at = NULL, harness_description = NULL
RETURNING session_revision`, r.id, r.harness, machineID).Scan(&revision); err != nil {
			return nil, err
		}
		// Antigravity starts record the machine's session revision. The other harnesses use the
		// sign-in revision to refresh living agents after a replacement. Their first credential
		// also needs a positive revision so that Models can bind a launch to it.
		if _, err := tx.Exec(ctx, `
UPDATE sign_ins SET revision = CASE WHEN harness = 'antigravity' THEN revision
    ELSE greatest(1, revision + CASE WHEN $2 THEN 1 ELSE 0 END) END,
    secret_changed_at = clock_timestamp()
WHERE id = $1`, r.id, replaced && r.harness != HarnessAntigravity); err != nil {
			return nil, err
		}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidDocument)
	}
	if sharedMaterial != nil {
		if sharedDocument {
			if r.registryID == "claude-acp" {
				if err := scheduleClaudeRenewal(ctx, tx, r.id, sharedMaterial); err != nil {
					return nil, err
				}
			}
			err = tx.QueryRow(ctx, `UPDATE sign_ins SET has_token=true,
                revision=greatest(revision, document_revision) + 1, document_revision=greatest(revision, document_revision) + 1,
                secret_changed_at=clock_timestamp() WHERE id=$1 RETURNING document_revision`, r.id).Scan(&revision)
			if err == nil {
				err = recordSessionDelivery(ctx, tx, r, machineID, revision)
			}
		} else {
			revision, err = advanceSharedSecret(ctx, tx, r.id)
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
UPDATE sign_in_machines SET state = 'not_checked', checked_at = NULL, harness_description = NULL
WHERE sign_in_id = $1 AND (NOT $3 OR machine_id = $2 OR state <> 'signed_out')`, r.id, machineID, sharedDocument); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE sign_in_attempts SET stored = true WHERE id = $1`, a.id); err != nil {
		return nil, err
	}
	if a.method != methodRegistry {
		if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
			return nil, err
		}
	} else if sharedDocument {
		for _, target := range descriptionMachines {
			if target != machineID {
				if err := s.queueSignInCheck(ctx, tx, target, r); err != nil {
					return nil, err
				}
			}
		}
	}
	if a.method == methodRegistry {
		// The runner opened a fresh ACP session using only the restored home before publishing it.
		// A late report from a previous check of this same revision must not undo the login.
		if _, err := tx.Exec(ctx, `UPDATE sign_in_machines SET state='works', checked_at=clock_timestamp(),
            check_failure=0, registry_check_id=NULL, retry_count=0, retry_after=NULL
            WHERE sign_in_id=$1 AND machine_id=$2`, r.id, machineID); err != nil {
			return nil, err
		}
		if s.prepareProfile != nil {
			if err := s.prepareProfile(ctx, tx, machineID, r.harness, r.registryID, r.id, uint64(revision)); err != nil {
				return nil, err
			}
		}
	} else if s.refreshDescription != nil {
		// Check the account that just signed in even when another is the machine default.
		preferred, found, err := Preferred(ctx, tx, machineID, r.harness)
		if err != nil {
			return nil, err
		}
		if found && preferred.ID != r.id {
			if err := s.queueSignInCheck(ctx, tx, machineID, r); err != nil {
				return nil, err
			}
		}
	}
	// Registry agents renew only after their machine has a usable chat profile.
	if replaced && a.method != methodRegistry {
		if r.harness == HarnessAntigravity && !r.syncSession {
			if s.machineSecretChanged != nil {
				if err := s.machineSecretChanged(ctx, tx, r.id, machineID, revision); err != nil {
					return nil, err
				}
			}
		} else if s.secretChanged != nil {
			if err := s.secretChanged(ctx, tx, r.id); err != nil {
				return nil, err
			}
		}
	}
	if err := recordStanding(ctx, tx, r.id, store.Saved); err != nil {
		return nil, err
	}
	if sharedMaterial != nil {
		if err := s.secrets.WriteSecret(ctx, tokenName(r.id), sharedMaterial); err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errVault)
		}
	}
	if sessionMaterial != nil {
		if err := s.secrets.WriteSecret(ctx, sessionName(r.id, machineID), sessionMaterial); err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errVault)
		}
	}
	return &linkv1.PutSignInResponse{Revision: uint64(revision), Stored: true}, nil
}

// attemptsOfMachineRemoved deletes the attempts of a removed machine, in the write of the removal.
func (s *Service) attemptsOfMachineRemoved(ctx context.Context, tx *store.Tx, machineID string) ([]string, error) {
	rows, err := tx.Query(ctx, `DELETE FROM sign_in_attempts WHERE machine_id = $1 RETURNING id, sign_in_id`, machineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var signIns []string
	for rows.Next() {
		var attemptID, signInID string
		if err := rows.Scan(&attemptID, &signInID); err != nil {
			return nil, err
		}
		s.outputs.end(attemptID)
		signIns = append(signIns, signInID)
	}
	return signIns, rows.Err()
}

// outputPiece is one masked piece of an attempt's output.
type outputPiece struct {
	offset           uint64
	data             []byte
	authorizationURL string
	methods          []string
}

// attemptOutput is the output of one attempt in memory.
type attemptOutput struct {
	pieces  []outputPiece
	size    int
	opened  time.Time
	endedAt time.Time
	wake    chan struct{}
}

// attemptOutputs keeps output in memory only, at most 64 KiB per open attempt (rule 74). Ended output is purged. It is never logged or stored.
type attemptOutputs struct {
	mu   sync.Mutex
	byID map[string]*attemptOutput
}

// get returns the output of an attempt, made when absent, and forgets outputs past their hour.
// The caller holds the lock.
func (o *attemptOutputs) get(id string) *attemptOutput {
	now := time.Now()
	if o.byID == nil {
		o.byID = map[string]*attemptOutput{}
	}
	for key, out := range o.byID {
		ended := !out.endedAt.IsZero() && now.Sub(out.endedAt) > attemptShown
		forgotten := out.endedAt.IsZero() && now.Sub(out.opened) > attemptLifetime+attemptShown
		if key != id && (ended || forgotten) {
			delete(o.byID, key)
		}
	}
	out := o.byID[id]
	if out == nil {
		out = &attemptOutput{opened: now, wake: make(chan struct{})}
		o.byID[id] = out
	}
	return out
}

// changed wakes the followers of an output. The caller holds the lock.
func (out *attemptOutput) changed() {
	close(out.wake)
	out.wake = make(chan struct{})
}

// open makes the output of an attempt that the server knows.
func (o *attemptOutputs) open(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.get(id)
}

// put keeps a piece. A piece that repeats a kept piece, or that would pass 64 KiB in all, is
// dropped.
func (o *attemptOutputs) put(id string, offset uint64, data []byte, authorizationURL string, methods ...string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.get(id)
	if !out.endedAt.IsZero() {
		return
	}
	for _, p := range out.pieces {
		if p.offset == offset && bytes.Equal(p.data, data) && p.authorizationURL == authorizationURL && slices.Equal(p.methods, methods) {
			return
		}
	}
	if out.size+len(data) > link.SignInOutputLimit {
		return
	}
	out.pieces = append(out.pieces, outputPiece{offset: offset, data: bytes.Clone(data), authorizationURL: authorizationURL, methods: slices.Clone(methods)})
	out.size += len(data)
	out.changed()
}

// end marks the output of an attempt as ended and wakes its followers.
func (o *attemptOutputs) end(id string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.get(id)
	if out.endedAt.IsZero() {
		out.endedAt = time.Now()
	}
	for _, p := range out.pieces {
		clear(p.data)
	}
	out.pieces = nil
	out.size = 0
	out.changed()
}

// since returns the pieces after the first n, and a channel that closes at the next change.
func (o *attemptOutputs) since(id string, n int) ([]outputPiece, <-chan struct{}) {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.byID[id]
	if out == nil || !out.endedAt.IsZero() {
		closed := make(chan struct{})
		return nil, closed
	}
	if n >= len(out.pieces) {
		return nil, out.wake
	}
	pieces := append([]outputPiece(nil), out.pieces[n:]...)
	for i := range pieces {
		pieces[i].data = bytes.Clone(pieces[i].data)
	}
	return pieces, out.wake
}

// scrub overwrites every whole occurrence of a secret in the kept pieces of an attempt, in case a
// piece reached the server before the machine masked it. The machine masks the token before any
// byte of it is relayed, so this is a second line only.
func (o *attemptOutputs) scrub(id string, secret []byte) {
	if len(secret) == 0 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.byID[id]
	if out == nil {
		return
	}
	mask := bytes.Repeat([]byte("*"), len(secret))
	for i := range out.pieces {
		out.pieces[i].data = bytes.ReplaceAll(out.pieces[i].data, secret, mask)
		if strings.Contains(out.pieces[i].authorizationURL, string(secret)) {
			out.pieces[i].authorizationURL = ""
		}
	}
}
