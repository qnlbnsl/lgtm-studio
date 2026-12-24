package signins

import (
	"context"
	"encoding/binary"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Commands is the part of the link that the service uses: the presence of machines and the queue
// of their commands. The caller of EnqueueCommand holds the machine's lock.
type Commands interface {
	Presence(ctx context.Context, q machines.Querier, ids []string) (map[string]machines.Presence, error)
	EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error)
}

// StopAgentsFunc stops every living agent whose start used the sign-in, as the owner's Stop does,
// and records in each agent's thread that its sign-in was removed. It runs in the removal's write.
type StopAgentsFunc func(ctx context.Context, tx *store.Tx, signInID string) error

// SecretChangedFunc hears, in the write of the change, that the secret of a sign-in changed, so
// that its living agents take the new secret after their current turn (rule 21).
type SecretChangedFunc func(ctx context.Context, tx *store.Tx, signInID string) error

// CurrentStartFunc reports, in the link's write, whether the current start of a living agent of the
// machine received the sign-in. The Agents part records the sign-in of each start.
type CurrentStartFunc func(ctx context.Context, tx *store.Tx, machineID, signInID string) (bool, error)

// Service implements the generated SignInService and answers the two link calls of sign-ins.
type Service struct {
	store          *store.Store
	sessions       *auth.Sessions
	secrets        Secrets
	registry       *machines.Registry
	commands       Commands
	follower       *store.Follower
	watchShutdown  context.Context
	platformFields []*lgtmv1.PlatformFields
	logger         *slog.Logger
	loggedAttempts sync.Map

	stopAgents           StopAgentsFunc
	secretChanged        SecretChangedFunc
	machineSecretChanged func(context.Context, *store.Tx, string, string, int64) error
	currentStart         CurrentStartFunc
	generation           CurrentStartFunc
	prepareProfile       func(context.Context, *store.Tx, string, string, string, string, uint64) error
	refreshDescription   func(context.Context, *store.Tx, string, string, *string) (bool, error)

	// outputs keeps the output of each attempt in memory only (rule 74).
	outputs attemptOutputs
}

var _ lgtmv1connect.SignInServiceHandler = (*Service)(nil)

// Options holds the collaborators of the service.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	Secrets  Secrets
	Registry *machines.Registry
	Commands Commands
	Follower *store.Follower
	// Shutdown ends every watch with `unavailable` when it ends. Nil never ends.
	Shutdown context.Context
	// PlatformFields holds the pinned Claude Code methods recorded by the preflight.
	PlatformFields []*lgtmv1.PlatformFields
	// Logger receives structured operational outcomes. Nil discards them.
	Logger *slog.Logger
}

// NewService returns the Sign-ins service.
// Each startup creates a fresh output cache. No relayed terminal output is read
// from storage. Migration 0005 also invalidates legacy Claude terminal attempts,
// so queued reports for them cannot repopulate this cache after the upgrade.
func NewService(options Options) *Service {
	logger := options.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Service{
		store: options.Store, sessions: options.Sessions, secrets: options.Secrets, registry: options.Registry,
		commands: options.Commands, follower: options.Follower, watchShutdown: options.Shutdown,
		platformFields: slices.Clone(options.PlatformFields), logger: logger,
	}
}

// SetStopAgents installs the Agents part's stop of the agents of a removed sign-in. Without it, a
// removal stops no agent. It is set before the server serves.
func (s *Service) SetStopAgents(stop StopAgentsFunc) { s.stopAgents = stop }

// SetCurrentStart installs the Agents part's answer to whether a current start of a machine
// received a sign-in, so that GetSignIn also serves a start whose command has settled. Without it,
// only an unsettled command names a sign-in. It is set before the server serves.
func (s *Service) SetCurrentStart(current CurrentStartFunc) { s.currentStart = current }

// SetGeneration installs the model policy's answer to whether a text generation that the server
// dispatched to a machine, such as a Git message, runs with a sign-in. A generation is a machine
// call and has no stored command. It is set before the server serves.
func (s *Service) SetGeneration(holds CurrentStartFunc) { s.generation = holds }

// SetSecretChanged installs the Agents part's hand-over of a changed secret to living agents. It
// is set before the server serves.
func (s *Service) SetSecretChanged(changed SecretChangedFunc) { s.secretChanged = changed }

// AddSignIn adds a sign-in, last in the order of its harness. An omitted secret creates a
// subscription that waits for a sign-in on a machine.
func (s *Service) AddSignIn(ctx context.Context, req *connect.Request[lgtmv1.AddSignInRequest]) (*connect.Response[lgtmv1.AddSignInResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	if msg.GetSyncSession() && msg.GetSecret() != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidSecret)
	}
	published := msg.GetRegistryId()
	if published != "" && (!msg.GetSyncSession() || published != msg.GetHarness() && !(validHarness(msg.GetHarness()) && published == msg.GetHarness()+"-acp")) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidHarness)
	}
	if published == "" && !validHarness(msg.GetHarness()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidHarness)
	}
	if published != "" {
		if !registryhome.ValidID(published) || msg.GetSecret() != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidHarness)
		}
	}
	if published != "" {
		agents, err := releaseAgents()
		if err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errRegistry)
		}
		if !slices.ContainsFunc(agents, func(a *lgtmv1.RegistryAgent) bool { return a.Id == published }) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidHarness)
		}
	}
	if !validName(msg.GetName()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidName)
	}
	input := secretInput{kind: subscriptionKind}
	var material []byte
	switch secret := msg.GetSecret().(type) {
	case nil:
	case *lgtmv1.AddSignInRequest_ClaudeToken:
		input.token = secret.ClaudeToken
	case *lgtmv1.AddSignInRequest_ApiKey:
		input = secretInput{kind: keyKind, token: secret.ApiKey}
	case *lgtmv1.AddSignInRequest_Platform:
		input = secretInput{kind: platformKind, platform: secret.Platform}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidSecret)
	}
	if msg.GetSecret() != nil {
		material, err = s.validateSecret(msg.GetHarness(), input)
		if err != nil {
			return nil, publicError(err)
		}
		defer clear(material)
	}
	id, err := store.NewID()
	if err != nil {
		return nil, publicError(err)
	}
	fields := []string{msg.GetHarness(), msg.GetName(), strconv.FormatBool(material != nil)}
	if msg.GetSyncSession() {
		fields = append(fields, "sync_session", msg.GetRegistryId())
	}
	if input.kind != subscriptionKind {
		fields = append(fields, input.kind, input.platform.GetPlatform())
	}
	write := receipt(key, lgtmv1connect.SignInServiceAddSignInProcedure, fields...)
	wroteSecret := false
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := lockHarness(ctx, tx, msg.GetHarness()); err != nil {
			return nil, err
		}
		var taken bool
		var count int32
		err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM sign_ins WHERE harness = $1 AND name = $2),
       (SELECT count(*) FROM sign_ins WHERE harness = $1)::integer`, msg.GetHarness(), msg.GetName()).Scan(&taken, &count)
		if err != nil {
			return nil, err
		}
		if taken {
			return nil, errNameTaken
		}
		var descriptionMachines []string
		revision := 0
		if material != nil {
			revision = 1
			descriptionMachines, err = s.lockDescriptionMachines(ctx, tx, "", true)
			if err != nil {
				return nil, err
			}
		}
		_, err = tx.Exec(ctx, `
INSERT INTO sign_ins (id, harness, name, position, enabled, has_token, revision, added_at, secret_changed_at, kind, platform, sync_session, registry_id)
VALUES ($1, $2, $3, $4, true, $5, $6, clock_timestamp(), clock_timestamp(), $7, nullif($8, ''), $9,$10)`,
			id, msg.GetHarness(), msg.GetName(), count, material != nil, revision, input.kind, input.platform.GetPlatform(), msg.GetSyncSession(), msg.GetRegistryId())
		if err != nil {
			return nil, err
		}
		if err := s.refreshDescriptions(ctx, tx, msg.GetHarness(), descriptionMachines); err != nil {
			return nil, err
		}
		if material != nil {
			if err := s.secrets.WriteSecret(ctx, tokenName(id), material); err != nil {
				return nil, errVault
			}
			wroteSecret = true
		}
		if err := recordChange(tx, id, store.Saved); err != nil {
			return nil, err
		}
		signIn, err := projectOne(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&lgtmv1.AddSignInResponse{SignIn: signIn})
	})
	if err != nil {
		if wroteSecret {
			s.forgetUnstoredToken(ctx, id, err)
		}
		return nil, publicError(err)
	}
	response := &lgtmv1.AddSignInResponse{}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// forgetUnstoredToken deletes the token of a new sign-in whose row did not commit, so that no token
// stays in OpenBao without a sign-in. When the database could not say whether the write committed,
// the token stays.
func (s *Service) forgetUnstoredToken(ctx context.Context, id string, cause error) {
	var failed *store.Error
	if errors.As(cause, &failed) && failed.Outcome() == store.OutcomeUnknown {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), forgetTimeout)
	defer cancel()
	_ = s.store.Write(cleanup, func(ctx context.Context, tx *store.Tx) error {
		var stored bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_ins WHERE id = $1)`, id).Scan(&stored); err != nil || stored {
			return err
		}
		return s.secrets.DeleteSecret(ctx, tokenName(id))
	})
}

// ReplaceSignInSecret replaces the shared secret of a sign-in. Its kind stays fixed, every
// machine's state goes back to not checked, and living agents take the secret after their turn.
func (s *Service) ReplaceSignInSecret(ctx context.Context, req *connect.Request[lgtmv1.ReplaceSignInSecretRequest]) (*connect.Response[lgtmv1.ReplaceSignInSecretResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	if !lowerUUID.MatchString(msg.GetSignInId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	var input secretInput
	switch secret := msg.GetSecret().(type) {
	case *lgtmv1.ReplaceSignInSecretRequest_ClaudeToken:
		input = secretInput{kind: subscriptionKind, token: secret.ClaudeToken}
	case *lgtmv1.ReplaceSignInSecretRequest_ApiKey:
		input = secretInput{kind: keyKind, token: secret.ApiKey}
	case *lgtmv1.ReplaceSignInSecretRequest_Platform:
		input = secretInput{kind: platformKind, platform: secret.Platform}
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidSecret)
	}
	if input.kind != platformKind && !validToken(input.token) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidToken)
	}
	id := msg.GetSignInId()
	fields := []string{id}
	if input.kind != subscriptionKind {
		fields = append(fields, input.kind, input.platform.GetPlatform())
	}
	write := receipt(key, lgtmv1connect.SignInServiceReplaceSignInSecretProcedure, fields...)
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		descriptionMachines, err := s.lockMachinesForSecretChange(ctx, tx, input.kind)
		if err != nil {
			return nil, err
		}
		r, err := lockRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if r.kind != input.kind {
			return nil, errSecretKind
		}
		material, err := s.validateSecret(r.harness, input)
		if err != nil {
			return nil, err
		}
		defer clear(material)
		if input.kind == platformKind {
			if r.hasToken {
				if err := s.queueCredentialDeletion(ctx, tx, r, descriptionMachines); err != nil {
					return nil, err
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE sign_ins SET platform = $2 WHERE id = $1`, id, input.platform.GetPlatform()); err != nil {
				return nil, err
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE sign_ins SET has_token = true, revision = greatest(revision, document_revision) + 1, document_revision = 0, secret_changed_at = clock_timestamp()
WHERE id = $1`, id); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
UPDATE sign_in_machines SET state = 'not_checked', checked_at = NULL, harness_description = NULL WHERE sign_in_id = $1`, id); err != nil {
			return nil, err
		}
		if s.secretChanged != nil {
			if err := s.secretChanged(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
			return nil, err
		}
		if err := recordChange(tx, id, store.Saved); err != nil {
			return nil, err
		}
		signIn, err := projectOne(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		response, err := proto.Marshal(&lgtmv1.ReplaceSignInSecretResponse{SignIn: signIn})
		if err != nil {
			return nil, err
		}
		if err := s.secrets.WriteSecret(ctx, tokenName(id), material); err != nil {
			return nil, errVault
		}
		return response, nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	response := &lgtmv1.ReplaceSignInSecretResponse{}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// UpdateSignIn renames a sign-in, turns it on or off, moves it in the order of its harness, or sets
// its model for new agents. A sign-in that is turned off loses its marks for new agents.
func (s *Service) UpdateSignIn(ctx context.Context, req *connect.Request[lgtmv1.UpdateSignInRequest]) (*connect.Response[lgtmv1.UpdateSignInResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	if !lowerUUID.MatchString(msg.GetSignInId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	if msg.Name != nil && !validName(msg.GetName()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidName)
	}
	if msg.DefaultModelId != nil && msg.GetDefaultModelId() != "" && !validModel(msg.GetDefaultModelId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidModel)
	}
	id := msg.GetSignInId()
	write := receipt(key, lgtmv1connect.SignInServiceUpdateSignInProcedure, id,
		optionalText(msg.Name), optionalText(boolText(msg.Enabled)), optionalText(uintText(msg.Position)),
		optionalText(msg.DefaultModelId))
	reply, err := s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		current, err := readRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if err := lockHarness(ctx, tx, current.harness); err != nil {
			return nil, err
		}
		var descriptionMachines []string
		if msg.Enabled != nil || msg.Position != nil {
			descriptionMachines, err = s.lockDescriptionMachines(ctx, tx, "", true)
			if err != nil {
				return nil, err
			}
		}
		r, err := lockRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if msg.Name != nil && msg.GetName() != r.name {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM sign_ins WHERE harness = $1 AND name = $2)`,
				r.harness, msg.GetName()).Scan(&taken); err != nil {
				return nil, err
			}
			if taken {
				return nil, errNameTaken
			}
			if _, err := tx.Exec(ctx, `UPDATE sign_ins SET name = $2 WHERE id = $1`, id, msg.GetName()); err != nil {
				return nil, err
			}
		}
		if msg.Enabled != nil {
			if _, err := tx.Exec(ctx, `UPDATE sign_ins SET enabled = $2 WHERE id = $1`, id, msg.GetEnabled()); err != nil {
				return nil, err
			}
			if !msg.GetEnabled() {
				if _, err := tx.Exec(ctx, `UPDATE sign_in_machines SET preferred = false WHERE sign_in_id = $1`, id); err != nil {
					return nil, err
				}
			}
		}
		if msg.DefaultModelId != nil {
			var model *string
			if msg.GetDefaultModelId() != "" {
				value := msg.GetDefaultModelId()
				model = &value
			}
			if _, err := tx.Exec(ctx, `UPDATE sign_ins SET default_model_id = $2 WHERE id = $1`, id, model); err != nil {
				return nil, err
			}
		}
		if msg.Position != nil {
			moved, err := move(ctx, tx, r, msg.GetPosition())
			if err != nil {
				return nil, err
			}
			if err := recordChanges(tx, moved); err != nil {
				return nil, err
			}
		}
		if err := recordChange(tx, id, store.Saved); err != nil {
			return nil, err
		}
		if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
			return nil, err
		}
		signIn, err := projectOne(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&lgtmv1.UpdateSignInResponse{SignIn: signIn})
	})
	if err != nil {
		return nil, publicError(err)
	}
	response := &lgtmv1.UpdateSignInResponse{}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(response), nil
}

// move places a sign-in at a new position of its harness's order and shifts the sign-ins between.
// A position past the end moves it last. It returns the other sign-ins whose position changed.
func move(ctx context.Context, tx *store.Tx, r record, position uint32) ([]string, error) {
	var count int64
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM sign_ins WHERE harness = $1`, r.harness).Scan(&count); err != nil {
		return nil, err
	}
	target := int64(position)
	if target > count-1 {
		target = count - 1
	}
	from := int64(r.position)
	if target == from {
		return nil, nil
	}
	var moved []string
	var err error
	if target < from {
		moved, err = collectIDs(ctx, tx, `
UPDATE sign_ins SET position = position + 1
WHERE harness = $1 AND position >= $2 AND position < $3 AND id <> $4 RETURNING id`, r.harness, target, from, r.id)
	} else {
		moved, err = collectIDs(ctx, tx, `
UPDATE sign_ins SET position = position - 1
WHERE harness = $1 AND position > $2 AND position <= $3 AND id <> $4 RETURNING id`, r.harness, from, target, r.id)
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE sign_ins SET position = $2 WHERE id = $1`, r.id, target); err != nil {
		return nil, err
	}
	return moved, nil
}

// RemoveSignIn stops the agents that run with a sign-in, deletes its secrets from OpenBao, and
// removes its records. The secrets go first: when their deletion fails, the sign-in stays, and the
// owner can remove it again.
func (s *Service) RemoveSignIn(ctx context.Context, req *connect.Request[lgtmv1.RemoveSignInRequest]) (*connect.Response[lgtmv1.RemoveSignInResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	id := req.Msg.GetSignInId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	write := receipt(key, lgtmv1connect.SignInServiceRemoveSignInProcedure, id)
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		current, err := readRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if err := lockHarness(ctx, tx, current.harness); err != nil {
			return nil, err
		}
		descriptionMachines, err := s.lockMachinesForSecretChange(ctx, tx, current.kind)
		if err != nil {
			return nil, err
		}
		r, err := lockRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if s.stopAgents != nil {
			if err := s.stopAgents(ctx, tx, id); err != nil {
				return nil, err
			}
		}
		if r.kind == platformKind {
			if err := s.queueCredentialDeletion(ctx, tx, r, descriptionMachines); err != nil {
				return nil, err
			}
		}
		machineIDs, err := collectIDs(ctx, tx, `SELECT machine_id FROM sign_in_machines WHERE sign_in_id = $1 FOR UPDATE`, id)
		if err != nil {
			return nil, err
		}
		for _, machineID := range machineIDs {
			if err := s.secrets.DeleteSecret(ctx, sessionName(id, machineID)); err != nil {
				return nil, errVault
			}
		}
		if err := s.secrets.DeleteSecret(ctx, tokenName(id)); err != nil {
			return nil, errVault
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sign_ins WHERE id = $1`, id); err != nil {
			return nil, err
		}
		moved, err := collectIDs(ctx, tx, `
UPDATE sign_ins SET position = position - 1 WHERE harness = $1 AND position > $2 RETURNING id`, r.harness, r.position)
		if err != nil {
			return nil, err
		}
		if err := recordChanges(tx, moved); err != nil {
			return nil, err
		}
		if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
			return nil, err
		}
		return []byte{}, recordChange(tx, id, store.Removed)
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.RemoveSignInResponse{}), nil
}

// CheckSignIn describes the harness with the sign-in on each online machine where the sign-in can
// be used. The outcomes arrive through the watch.
func (s *Service) CheckSignIn(ctx context.Context, req *connect.Request[lgtmv1.CheckSignInRequest]) (*connect.Response[lgtmv1.CheckSignInResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	id := req.Msg.GetSignInId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	if s.commands == nil || s.registry == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("No part sends commands to machines."))
	}
	write := receipt(key, lgtmv1connect.SignInServiceCheckSignInProcedure, id)
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		// The sign-in is read without a lock: a hand-over holds a machine's lock and then reads it.
		r, err := readRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if !r.enabled {
			return nil, errTurnedOff
		}
		targets, err := s.checkTargets(ctx, tx, r)
		if err != nil {
			return nil, err
		}
		slices.Sort(targets)
		for _, machineID := range targets {
			if _, err := s.registry.Lock(ctx, tx, machineID); err != nil {
				if errors.Is(err, machines.ErrNoMachine) {
					continue
				}
				return nil, err
			}
			if err := s.queueSignInCheck(ctx, tx, machineID, r); err != nil {
				return nil, err
			}
		}
		return []byte{}, nil
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.CheckSignInResponse{}), nil
}

// queueSignInCheck describes a named account without changing the machine's preferred choice.
func (s *Service) queueSignInCheck(ctx context.Context, tx *store.Tx, machineID string, r record) error {
	if eligible, err := agentMachine(ctx, tx, machineID); err != nil || !eligible {
		return err
	}
	if r.syncSession {
		row, _, err := readMachineRow(ctx, tx, r.id, machineID)
		if err != nil || row.state == "signed_out" {
			return err
		}
	}
	return enqueueSignInCheck(ctx, tx, s.commands, machineID, r)
}

func enqueueSignInCheck(ctx context.Context, tx *store.Tx, commands Commands, machineID string, r record) error {
	command := &linkv1.Command{Action: &linkv1.Command_DescribeHarness{
		DescribeHarness: &linkv1.DescribeHarness{Harness: r.harness, RegistryId: r.registryID, SignInId: &r.id},
	}}
	id, err := commands.EnqueueCommand(ctx, tx, machineID, command, describeLifetime)
	if err != nil || r.registryID == "" {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO sign_in_machines(sign_in_id,harness,machine_id,registry_check_id)
 VALUES ($1,$2,$3,$4) ON CONFLICT (sign_in_id,machine_id) DO UPDATE SET registry_check_id=EXCLUDED.registry_check_id`, r.id, r.harness, machineID, id)
	return err
}

// A registry check delivers the credential before the machine can verify it.
// Native checks also require the harness to be installed.
func (s *Service) checkTargets(ctx context.Context, tx *store.Tx, r record) ([]string, error) {
	var installed []string
	var err error
	if r.registryID != "" {
		installed, err = collectIDs(ctx, tx, agentMachineIDs)
	} else {
		installed, err = installedMachines(ctx, tx, r.harness)
	}
	if err != nil || len(installed) == 0 {
		return nil, err
	}
	presence, err := s.commands.Presence(ctx, tx, installed)
	if err != nil {
		return nil, err
	}
	var targets []string
	for _, machineID := range installed {
		if !presence[machineID].Held {
			continue
		}
		row, found, err := readMachineRow(ctx, tx, r.id, machineID)
		if err != nil {
			return nil, err
		}
		if r.hasToken || found && row.hasSession {
			targets = append(targets, machineID)
		}
	}
	return targets, nil
}

// readMachineRow reads the row of a sign-in on a machine without a lock.
func readMachineRow(ctx context.Context, q machines.Querier, id, machineID string) (machineRow, bool, error) {
	m, err := scanMachineRow(q.QueryRow(ctx, `
SELECT `+machineColumns+` FROM sign_in_machines WHERE sign_in_id = $1 AND machine_id = $2`, id, machineID))
	if isNoRows(err) {
		return machineRow{}, false, nil
	}
	return m, err == nil, err
}

// SignOut ends the affected attempts and sessions. Signing one machine out of a
// synchronized session preserves the document for the others. A token without
// machine sessions is always removed everywhere. Running agents keep running.
func (s *Service) SignOut(ctx context.Context, req *connect.Request[lgtmv1.SignInServiceSignOutRequest]) (*connect.Response[lgtmv1.SignInServiceSignOutResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	id := msg.GetSignInId()
	if !lowerUUID.MatchString(id) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidID)
	}
	if msg.RunnerId != nil && !lowerUUID.MatchString(msg.GetRunnerId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errInvalidMachine)
	}
	write := receipt(key, lgtmv1connect.SignInServiceSignOutProcedure, id, optionalText(msg.RunnerId))
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		// Serialize with command dispatch and PutSignIn even without a description hook.
		descriptionMachines, err := lockApprovedMachines(ctx, tx, "", true)
		if err != nil {
			return nil, err
		}
		r, err := lockRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		target := msg.RunnerId
		if r.hasToken && r.documentRevision == 0 {
			target = nil
		}
		// Each sign-in has at most one unfinished attempt.
		a, err := scanAttempt(tx.QueryRow(ctx, `SELECT `+attemptColumns+` FROM sign_in_attempts
WHERE sign_in_id = $1 AND ($2::text IS NULL OR machine_id = $2) AND ended_at IS NULL FOR UPDATE`, id, target))
		if err != nil && !isNoRows(err) {
			return nil, err
		}
		if err == nil {
			if err := s.cancelAttempt(ctx, tx, a); err != nil {
				return nil, err
			}
		}
		if r.hasToken && target == nil {
			if r.kind == platformKind {
				if err := s.queueCredentialDeletion(ctx, tx, r, descriptionMachines); err != nil {
					return nil, err
				}
			}
			if err := s.secrets.DeleteSecret(ctx, tokenName(id)); err != nil {
				return nil, errVault
			}
			if _, err := tx.Exec(ctx, `
UPDATE sign_ins SET has_token = false, revision = greatest(revision, document_revision) + 1, document_revision = 0, secret_changed_at = clock_timestamp()
WHERE id = $1`, id); err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `
UPDATE sign_in_machines SET state = 'signed_out', preferred = false, harness_description = NULL WHERE sign_in_id = $1`, id); err != nil {
				return nil, err
			}
			if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
				return nil, err
			}
			return []byte{}, recordChange(tx, id, store.Saved)
		}
		if !r.hasToken {
			machineIDs, err := collectIDs(ctx, tx, `
SELECT machine_id FROM sign_in_machines
WHERE sign_in_id = $1 AND ($2::text IS NULL OR machine_id = $2) ORDER BY machine_id FOR UPDATE`, id, target)
			if err != nil {
				return nil, err
			}
			for _, machineID := range machineIDs {
				if err := s.secrets.DeleteSecret(ctx, sessionName(id, machineID)); err != nil {
					return nil, errVault
				}
			}
		}
		if target != nil {
			descriptionMachines = slices.DeleteFunc(descriptionMachines, func(machine string) bool { return machine != *target })
			// An attempt or a shared session can precede the first delivery to this machine.
			if len(descriptionMachines) > 0 && (a.id != "" || r.documentRevision > 0) {
				if _, err := tx.Exec(ctx, `INSERT INTO sign_in_machines (sign_in_id, harness, machine_id)
VALUES ($1, $2, $3) ON CONFLICT (sign_in_id, machine_id) DO NOTHING`, id, r.harness, *target); err != nil {
					return nil, err
				}
			}
		}
		if _, err := tx.Exec(ctx, `
UPDATE sign_in_machines
SET state = 'signed_out', preferred = false, has_session = false, harness_description = NULL,
    session_revision = CASE WHEN $3 THEN 0 WHEN has_session THEN session_revision + 1 ELSE session_revision END
WHERE sign_in_id = $1 AND ($2::text IS NULL OR machine_id = $2)`, id, target, r.documentRevision > 0); err != nil {
			return nil, err
		}
		if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
			return nil, err
		}
		return []byte{}, recordChange(tx, id, store.Saved)
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SignInServiceSignOutResponse{}), nil
}

// SetMachinePreferred marks a sign-in as the one for new agents of its harness on a machine, and
// unmarks the sign-in that held the mark there. Only an enabled sign-in that can be used on the
// machine can be marked.
func (s *Service) SetMachinePreferred(ctx context.Context, req *connect.Request[lgtmv1.SetMachinePreferredRequest]) (*connect.Response[lgtmv1.SetMachinePreferredResponse], error) {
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
	write := receipt(key, lgtmv1connect.SignInServiceSetMachinePreferredProcedure, id, machineID,
		strconv.FormatBool(msg.GetPreferred()))
	_, err = s.store.WriteOnce(ctx, write, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		descriptionMachines, err := s.lockDescriptionMachines(ctx, tx, machineID, true)
		if err != nil {
			return nil, err
		}
		r, err := lockRecord(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		known, err := agentMachine(ctx, tx, machineID)
		if err != nil {
			return nil, err
		}
		if !known {
			return nil, errNoMachine
		}
		row, found, err := lockMachineRow(ctx, tx, id, machineID)
		if err != nil {
			return nil, err
		}
		if !msg.GetPreferred() {
			if _, err := tx.Exec(ctx, `
UPDATE sign_in_machines SET preferred = false WHERE sign_in_id = $1 AND machine_id = $2`, id, machineID); err != nil {
				return nil, err
			}
			if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
				return nil, err
			}
			return []byte{}, recordChange(tx, id, store.Saved)
		}
		if !r.enabled {
			return nil, errTurnedOff
		}
		if !usableOn(r, row, found) || (r.documentRevision > 0 && row.state == "signed_out") {
			return nil, errNotUsable
		}
		previous, err := collectIDs(ctx, tx, `
UPDATE sign_in_machines SET preferred = false
WHERE machine_id = $1 AND harness = $2 AND preferred AND sign_in_id <> $3 RETURNING sign_in_id`, machineID, r.harness, id)
		if err != nil {
			return nil, err
		}
		if err := recordChanges(tx, previous); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO sign_in_machines (sign_in_id, harness, machine_id, preferred) VALUES ($1, $2, $3, true)
ON CONFLICT (sign_in_id, machine_id) DO UPDATE SET preferred = true`, id, r.harness, machineID); err != nil {
			return nil, err
		}
		if err := s.refreshDescriptions(ctx, tx, r.harness, descriptionMachines); err != nil {
			return nil, err
		}
		return []byte{}, recordChange(tx, id, store.Saved)
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SetMachinePreferredResponse{}), nil
}

// projectOne reads the projection of one sign-in in the caller's write.
func projectOne(ctx context.Context, q machines.Querier, id string) (*lgtmv1.SignIn, error) {
	signIns, err := readSignIns(ctx, q, id)
	if err != nil {
		return nil, err
	}
	if len(signIns) == 0 {
		return nil, errNoSignIn
	}
	return signIns[0], nil
}

// requestKey returns the one nonempty request key that a change requires.
func requestKey(header http.Header) (string, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	return keys[0], nil
}

// receipt describes a keyed change. Its fingerprint holds the named fields and never a secret.
func receipt(key, procedure string, fields ...string) store.Request {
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

// optionalText encodes an absent value apart from every present one.
func optionalText(value *string) string {
	if value == nil {
		return "-"
	}
	return "+" + *value
}

func boolText(value *bool) *string {
	if value == nil {
		return nil
	}
	text := strconv.FormatBool(*value)
	return &text
}

func uintText(value *uint32) *string {
	if value == nil {
		return nil
	}
	text := strconv.FormatUint(uint64(*value), 10)
	return &text
}
