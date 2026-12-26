package signins

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/localmodel"
	"strings"

	"connectrpc.com/connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The refusals of the link calls. They name no sign-in and no secret.
var (
	errDenied = errors.New("The machine may not fetch this sign-in now.")
)

// The commands whose payload may name a sign-in that the machine then fetches.
var namingActions = []string{"start_agent", "describe_harness", "begin_sign_in"}

// SetLocalKey binds the optional key to one authenticated runner and
// endpoint. Reconfiguring without a key removes the previous credential.
func (s *Service) SetLocalKey(ctx context.Context, machine, base, key string) error {
	path := "sign-ins/opencode/machines/" + machine
	if key == "" {
		return s.secrets.DeleteSecret(ctx, path)
	}
	return s.secrets.WriteSecret(ctx, path, []byte(strings.TrimSuffix(base, "/")+"\n"+key))
}

// HandOut answers GetSignIn for an authenticated machine. It runs in the link's write, which holds
// the machine's lock. It answers only for an enabled sign-in that an unsettled command of this
// machine names, that the current start of an agent of this machine names, or that a text
// generation running on this machine names, and any other request gets `permission_denied`. A sign-in hands out its shared secret or this machine's session.
func (s *Service) HandOut(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetSignInRequest) (*linkv1.GetSignInResponse, error) {
	if err := requireAgentMachine(ctx, tx, machineID); err != nil {
		return nil, err
	}
	if base := req.LocalModelUrl; base != "" {
		if req.SignInId != "" || !localmodel.ValidURL(base) {
			return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
		}
		data, found, err := s.secrets.ReadSecret(ctx, "sign-ins/opencode/machines/"+machineID)
		if err != nil {
			return nil, err
		}
		defer clear(data)
		target, key, ok := strings.Cut(string(data), "\n")
		if found && (!ok || target != base) {
			return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
		}
		return &linkv1.GetSignInResponse{Material: &linkv1.GetSignInResponse_ApiKey{ApiKey: key}}, nil
	}
	id := req.GetSignInId()
	r, err := readRecord(ctx, tx, id)
	if errors.Is(err, errNoSignIn) {
		return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
	}
	if err != nil {
		return nil, err
	}
	if !r.enabled {
		return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
	}
	named, err := s.namedByMachine(ctx, tx, machineID, id)
	if err != nil {
		return nil, err
	}
	if !named {
		return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
	}
	if r.syncSession || r.kind != subscriptionKind || r.hasToken || r.harness == HarnessAntigravity {
		// Serialize the vault read with replacement so the material matches the row's revision.
		r, err = lockRecord(ctx, tx, id)
		if errors.Is(err, errNoSignIn) || (err == nil && !r.enabled) {
			return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
		}
		if err != nil {
			return nil, err
		}
	}
	if r.hasToken {
		if r.documentRevision > 0 {
			row, _, err := readMachineRow(ctx, tx, id, machineID)
			if err != nil {
				return nil, err
			}
			if row.state == "signed_out" {
				restoring, err := registryRestoreOpen(ctx, tx, machineID, id)
				if err != nil {
					return nil, err
				}
				if !restoring {
					return nil, connect.NewError(connect.CodePermissionDenied, errDenied)
				}
			}
		}
		material, found, err := s.secrets.ReadSecret(ctx, tokenName(id))
		defer clear(material)
		switch {
		case err != nil:
			return nil, connect.NewError(connect.CodeUnavailable, errVault)
		case !found:
			return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
		}
		if r.documentRevision > 0 {
			if !r.validSessionDocument(material) {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
			}
			if err := recordSessionDelivery(ctx, tx, r, machineID, r.documentRevision); err != nil {
				return nil, err
			}
			if r.registryID == "claude-acp" {
				return deliverClaude(ctx, tx, r, machineID, req.RenewalId, material)
			}
			return &linkv1.GetSignInResponse{Revision: uint64(r.documentRevision), Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: append([]byte(nil), material...)}}, nil
		}
		response := &linkv1.GetSignInResponse{Revision: uint64(r.revision)}
		switch r.kind {
		case keyKind:
			response.Material = &linkv1.GetSignInResponse_ApiKey{ApiKey: string(material)}
		case platformKind:
			document := &linkv1.PlatformSecret{}
			if err := proto.Unmarshal(material, document); err != nil || r.platform == nil || document.GetPlatform() != *r.platform {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
			}
			response.Material = &linkv1.GetSignInResponse_Platform{Platform: document}
		default:
			response.Material = &linkv1.GetSignInResponse_ClaudeToken{ClaudeToken: string(material)}
		}
		return response, nil
	}
	if r.kind != subscriptionKind {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
	}
	row, found, err := lockMachineRow(ctx, tx, id, machineID)
	if err != nil {
		return nil, err
	}
	if !found || !row.hasSession {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
	}
	document, present, err := s.secrets.ReadSecret(ctx, sessionName(id, machineID))
	switch {
	case err != nil:
		return nil, connect.NewError(connect.CodeUnavailable, errVault)
	case !present:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSecret)
	}
	return &linkv1.GetSignInResponse{
		Revision: uint64(row.sessionRevision),
		Material: &linkv1.GetSignInResponse_SessionDocument{SessionDocument: document},
	}, nil
}

// namedByMachine reports whether an unsettled command of the machine, a text generation that runs
// on it, or the current start of an agent of the machine, names the sign-in. A settled command keeps no payload, so the current
// starts come from the Agents part, which records the sign-in of each start.
func (s *Service) namedByMachine(ctx context.Context, tx *store.Tx, machineID, id string) (bool, error) {
	rows, err := tx.Query(ctx, `
SELECT payload FROM link_commands
WHERE machine_id = $1 AND outcome IS NULL AND staged_outcome IS NULL AND expires_at > clock_timestamp()
  AND action = ANY($2)`, machineID, namingActions)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return false, err
		}
		if commandNames(payload, id) {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	rows.Close()
	if restoring, err := registryRestoreOpen(ctx, tx, machineID, id); err != nil || restoring {
		return restoring, err
	}
	if s.generation != nil {
		if generating, err := s.generation(ctx, tx, machineID, id); err != nil || generating {
			return generating, err
		}
	}
	if s.currentStart == nil {
		return false, nil
	}
	return s.currentStart(ctx, tx, machineID, id)
}

func registryRestoreOpen(ctx context.Context, tx *store.Tx, machineID, id string) (bool, error) {
	var open bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_in_attempts
WHERE sign_in_id=$1 AND machine_id=$2 AND method='registry' AND reauth_revision=0
  AND ended_at IS NULL AND expires_at>clock_timestamp())`, id, machineID).Scan(&open)
	return open, err
}

// commandNames reports whether a stored command names the sign-in.
func commandNames(payload []byte, id string) bool {
	var command linkv1.Command
	if proto.Unmarshal(payload, &command) != nil {
		return false
	}
	switch {
	case command.GetStartAgent() != nil:
		return command.GetStartAgent().GetSignInId() == id
	case command.GetDescribeHarness() != nil:
		return command.GetDescribeHarness().GetSignInId() == id
	case command.GetBeginSignIn() != nil:
		return command.GetBeginSignIn().GetSignInId() == id
	}
	return false
}

func requireAgentMachine(ctx context.Context, tx *store.Tx, machineID string) error {
	eligible, err := agentMachine(ctx, tx, machineID)
	if err != nil {
		return err
	}
	if !eligible {
		return connect.NewError(connect.CodePermissionDenied, errDenied)
	}
	return nil
}

// Receive answers PutSignIn for an authenticated machine. It runs in the link's write, which holds
// the machine's lock. Without an attempt, it stores a renewal of this machine's session when the base
// revision is current. A stale base returns the current revision without storing anything.
// A call with an attempt stores the result of the attempt (attempts.go).
func (s *Service) Receive(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.PutSignInRequest) (*linkv1.PutSignInResponse, error) {
	if err := requireAgentMachine(ctx, tx, machineID); err != nil {
		return nil, err
	}
	if req.AttemptId != nil {
		r, err := readRecord(ctx, tx, req.GetSignInId())
		if errors.Is(err, errNoSignIn) || (err == nil && r.kind != subscriptionKind) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errNoAttempt)
		}
		if err != nil {
			return nil, err
		}
		return s.receiveAttempt(ctx, tx, machineID, req)
	}
	session, ok := req.GetDocument().(*linkv1.PutSignInRequest_SessionDocument)
	if !ok {
		// A token comes only from the sign-in terminal of an attempt.
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoAttempt)
	}
	id := req.GetSignInId()
	r, err := readRecord(ctx, tx, id)
	if errors.Is(err, errNoSignIn) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSession)
	}
	if err != nil {
		return nil, err
	}
	if r.kind != subscriptionKind {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSession)
	}
	if r.syncSession || r.harness == HarnessAntigravity {
		r, err = lockRecord(ctx, tx, id)
		if errors.Is(err, errNoSignIn) || (err == nil && !r.enabled) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSession)
		}
		if err != nil {
			return nil, err
		}
	}
	if !r.validSessionUpload(session.SessionDocument) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidDocument)
	}
	row, found, err := lockMachineRow(ctx, tx, id, machineID)
	if err != nil {
		return nil, err
	}
	if r.syncSession {
		if !found || row.sessionRevision == 0 || r.documentRevision == 0 || req.GetBaseRevision() == 0 {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSession)
		}
		if row.state == "signed_out" {
			restoring, err := registryRestoreOpen(ctx, tx, machineID, id)
			if err != nil {
				return nil, err
			}
			if !restoring {
				return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSession)
			}
		}
		if req.GetBaseRevision() != uint64(r.documentRevision) || row.sessionRevision != r.documentRevision {
			return &linkv1.PutSignInResponse{Revision: uint64(r.documentRevision)}, nil
		}
		if r.registryID == "claude-acp" {
			if err := finishClaudeRenewal(ctx, tx, r, machineID, req); err != nil {
				return nil, err
			}
		}
		var revision int64
		if err := tx.QueryRow(ctx, `UPDATE sign_ins SET document_revision = document_revision + 1 WHERE id=$1 RETURNING document_revision`, id).Scan(&revision); err != nil {
			return nil, err
		}
		if err := recordSessionDelivery(ctx, tx, r, machineID, revision); err != nil {
			return nil, err
		}
		if r.registryID != "" {
			// Other machines may still be checking the previous revision. Let the next
			// sweep replace those checks. The writer can report the new revision as
			// part of the check that performed this renewal.
			if _, err := tx.Exec(ctx, `UPDATE sign_in_machines
                SET registry_check_id=NULL, state='not_checked', checked_at=NULL, check_failure=0
                WHERE sign_in_id=$1 AND machine_id<>$2 AND state<>'signed_out'`, id, machineID); err != nil {
				return nil, err
			}
			if err := recordStanding(ctx, tx, id, store.Saved); err != nil {
				return nil, err
			}
		}
		if err := s.secrets.WriteSecret(ctx, tokenName(id), session.SessionDocument); err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errVault)
		}
		return &linkv1.PutSignInResponse{Revision: uint64(revision), Stored: true}, nil
	}
	if !found || !row.hasSession {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoSession)
	}
	if req.GetBaseRevision() != uint64(row.sessionRevision) {
		return &linkv1.PutSignInResponse{Revision: uint64(row.sessionRevision), Stored: false}, nil
	}

	var revision int64
	if err := tx.QueryRow(ctx, `
UPDATE sign_in_machines SET session_revision = session_revision + 1
WHERE sign_in_id = $1 AND machine_id = $2 RETURNING session_revision`, id, machineID).Scan(&revision); err != nil {
		return nil, err
	}
	if err := s.secrets.WriteSecret(ctx, sessionName(id, machineID), session.SessionDocument); err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, errVault)
	}
	return &linkv1.PutSignInResponse{Revision: uint64(revision), Stored: true}, nil
}

// A runner can renew only the version it actually received for an authorized launch.
func recordSessionDelivery(ctx context.Context, tx *store.Tx, r record, machineID string, revision int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,session_revision)
        VALUES ($1,$2,$3,$4) ON CONFLICT(sign_in_id,machine_id) DO UPDATE SET session_revision=EXCLUDED.session_revision,
 state=CASE WHEN sign_in_machines.session_revision<>EXCLUDED.session_revision AND $5 AND sign_in_machines.state<>'signed_out'
            THEN 'not_checked' ELSE sign_in_machines.state END,
 checked_at=CASE WHEN sign_in_machines.session_revision<>EXCLUDED.session_revision AND $5 AND sign_in_machines.state<>'signed_out'
                 THEN NULL ELSE sign_in_machines.checked_at END`, r.id, r.harness, machineID, revision, r.registryID != "")
	return err
}

func advanceSharedSecret(ctx context.Context, tx *store.Tx, id string) (int64, error) {
	var revision int64
	err := tx.QueryRow(ctx, `
UPDATE sign_ins SET has_token = true, revision = greatest(revision, document_revision) + 1, document_revision = 0, secret_changed_at = clock_timestamp()
WHERE id = $1 RETURNING revision`, id).Scan(&revision)
	return revision, err
}

// Validate uploads from older runners before advancing a revision or writing
// the vault. Keep existing documents readable so runners can request sign-in.
func (r record) validSessionUpload(document []byte) bool {
	if r.registryID == "claude-acp" {
		doc, ok := registryhome.Decode(document)
		if !ok || doc.Agent != r.registryID {
			return false
		}
		session, ok := registryhome.ReadClaudeSession(doc.Files[registryhome.ClaudeProfile])
		return ok && session.HasAccess()
	}
	return r.validSessionDocument(document)
}

func (r record) validSessionDocument(document []byte) bool {
	if r.registryID != "" {
		doc, ok := registryhome.Decode(document)
		return ok && doc.Agent == r.registryID
	}
	return validSession(r.harness, document)
}

// validSession checks the size and the shape of the harness's session document.
func validSession(harness string, document []byte) bool {
	if len(document) == 0 || len(document) > maxSessionBytes {
		return false
	}

	if harness == HarnessAntigravity {
		return validAntigravityPair(document)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(document, &object) != nil || object == nil {
		return false
	}
	if harness != HarnessCodex {
		return true
	}
	var tokens struct {
		AccessToken  *string `json:"access_token"`
		RefreshToken *string `json:"refresh_token"`
	}
	raw, ok := object["tokens"]
	if !ok || json.Unmarshal(raw, &tokens) != nil {
		return false
	}
	return tokens.AccessToken != nil && *tokens.AccessToken != "" &&
		tokens.RefreshToken != nil && *tokens.RefreshToken != ""
}

// MachineRemoved deletes the sessions of a removed machine from OpenBao, its rows of every sign-in
// (rule 13) and its attempts. It runs in the write of the removal. When OpenBao is out of reach, the
// removal fails and the machine stays.
func (s *Service) MachineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	attempted, err := s.attemptsOfMachineRemoved(ctx, tx, machineID)
	if err != nil {
		return err
	}
	if err := recordChanges(tx, attempted); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
SELECT sign_in_id, has_session FROM sign_in_machines WHERE machine_id = $1 ORDER BY sign_in_id FOR UPDATE`, machineID)
	if err != nil {
		return err
	}
	var ids, sessions []string
	for rows.Next() {
		var id string
		var hasSession bool
		if err := rows.Scan(&id, &hasSession); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
		if hasSession {
			sessions = append(sessions, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range sessions {
		if err := s.secrets.DeleteSecret(ctx, sessionName(id, machineID)); err != nil {
			return errVault
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sign_in_machines WHERE machine_id = $1`, machineID); err != nil {
		return err
	}
	return recordChanges(tx, ids)
}
