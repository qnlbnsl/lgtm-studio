package agentfiles

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/http"
	"strconv"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/managedfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// Service implements the generated AgentFilesService and the parts of the link that serve a
// start's files and secrets.
type Service struct {
	lgtmv1connect.UnimplementedAgentFilesServiceHandler

	store         *store.Store
	sessions      *auth.Sessions
	secrets       Secrets
	follower      *store.Follower
	watchShutdown context.Context
	restart       RestartFunc
}

var _ lgtmv1connect.AgentFilesServiceHandler = (*Service)(nil)

// Options holds the collaborators of the service.
type Options struct {
	Store    *store.Store
	Sessions *auth.Sessions
	Secrets  Secrets
	Follower *store.Follower
	// Shutdown ends every watch with `unavailable` when it ends. Nil never ends.
	Shutdown context.Context
}

// NewService returns the service of the agent files.
func NewService(options Options) *Service {
	return &Service{store: options.Store, sessions: options.Sessions, secrets: options.Secrets,
		follower: options.Follower, watchShutdown: options.Shutdown}
}

var (
	errBothLevels = errors.New("A level is the global level, a repository's or a project's, never two.")
	errBadID      = errors.New("The identifier is invalid.")
	errBadHash    = errors.New("The SHA-256 must be 32 bytes.")
	errBadRole    = errors.New("The role has no text.")
	errInternal   = errors.New("The server could not complete the request.")
)

// levelRef reads the level that a request names (the rule of WatchLevel).
func levelRef(projectID, repositoryID *string) (LevelRef, error) {
	if projectID != nil && repositoryID != nil {
		return LevelRef{}, connect.NewError(connect.CodeInvalidArgument, errBothLevels)
	}
	if (projectID != nil && !validID(*projectID)) || (repositoryID != nil && !validID(*repositoryID)) {
		return LevelRef{}, connect.NewError(connect.CodeInvalidArgument, errBadID)
	}
	ref := LevelRef{}
	if projectID != nil {
		ref.ProjectID = *projectID
	}
	if repositoryID != nil {
		ref.RepositoryID = *repositoryID
	}
	return ref, nil
}

func validID(id string) bool { return id != "" && len(id) <= 128 }

func requestKey(header http.Header) (string, error) {
	keys := header.Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return "", connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	}
	return keys[0], nil
}

// receipt describes a keyed change. Its fingerprint is a hash of the named fields, so that a
// large save keeps a small receipt, and it never holds a secret's value.
func receipt(key, procedure string, fields ...[]byte) store.Request {
	h := sha256.New()
	var length [8]byte
	for _, field := range fields {
		binary.BigEndian.PutUint64(length[:], uint64(len(field)))
		h.Write(length[:])
		h.Write(field)
	}
	const version = 1
	return store.Request{
		Key: key, Caller: "owner", Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: h.Sum(nil)},
	}
}

func levelFields(ref LevelRef, base uint64) [][]byte {
	return [][]byte{[]byte(ref.key()), []byte(strconv.FormatUint(base, 10))}
}

// saveAndRead runs a keyed save of a level and returns the level at the revision it stored.
func (s *Service) saveAndRead(ctx context.Context, header http.Header, procedure string, ref LevelRef, fields [][]byte,
	save func(context.Context, *store.Tx) (uint64, error)) (*lgtmv1.Level, error) {
	key, err := requestKey(header)
	if err != nil {
		return nil, err
	}
	// The store passes only its domain errors out of a write, so a refusal that names a key is
	// kept beside the write.
	var refused *ValidationError
	reply, err := s.store.WriteOnce(ctx, receipt(key, procedure, fields...), func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		revision, err := save(ctx, tx)
		if errors.As(err, &refused) {
			return nil, errRefusedSave
		}
		if err != nil {
			return nil, err
		}
		return binary.BigEndian.AppendUint64(nil, revision), nil
	})
	if errors.Is(err, errRefusedSave) && refused != nil {
		return nil, publicError(refused)
	}
	if err != nil {
		return nil, publicError(err)
	}
	if len(reply) != 8 {
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}
	var level *lgtmv1.Level
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		level, err = readRevision(ctx, tx, ref, binary.BigEndian.Uint64(reply))
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return level, nil
}

// SaveText saves the guardrail text of a level.
func (s *Service) SaveText(ctx context.Context, req *connect.Request[lgtmv1.SaveTextRequest]) (*connect.Response[lgtmv1.SaveTextResponse], error) {
	msg := req.Msg
	ref, err := levelRef(msg.ProjectId, msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	if err := validateText(msg.GetText()); err != nil {
		return nil, publicError(err)
	}
	fields := append(levelFields(ref, msg.GetBaseRevision()), []byte(msg.GetText()), []byte(msg.GetMode().String()))
	level, err := s.saveAndRead(ctx, req.Header(), lgtmv1connect.AgentFilesServiceSaveTextProcedure, ref, fields,
		func(ctx context.Context, tx *store.Tx) (uint64, error) {
			return s.saveLevel(ctx, tx, ref, msg.GetBaseRevision(), func(level *lgtmv1.Level) (*lgtmv1.Level, error) {
				level.Text, level.TextMode = msg.GetText(), msg.GetMode()
				return level, nil
			})
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.SaveTextResponse{Level: level}), nil
}

// SaveDocument saves the document of one harness of a level.
func (s *Service) SaveDocument(ctx context.Context, req *connect.Request[lgtmv1.SaveDocumentRequest]) (*connect.Response[lgtmv1.SaveDocumentResponse], error) {
	msg := req.Msg
	ref, err := levelRef(msg.ProjectId, msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	table, err := validateDocument(msg.GetHarness(), msg.GetText(), nil)
	if err != nil {
		return nil, publicError(err)
	}
	// Check the edited document here so unrelated saves can still preserve a historical
	// document with unsupported keys.
	if msg.GetHarness() == HarnessAntigravity {
		for _, key := range sortedKeys(table) {
			if !managedfiles.AntigravitySetting(key) {
				return nil, publicError(invalid("Studio cannot apply the Antigravity setting %q.", key))
			}
		}
	}
	fields := append(levelFields(ref, msg.GetBaseRevision()), []byte(msg.GetHarness()), []byte(msg.GetText()), []byte(msg.GetMode().String()))
	level, err := s.saveAndRead(ctx, req.Header(), lgtmv1connect.AgentFilesServiceSaveDocumentProcedure, ref, fields,
		func(ctx context.Context, tx *store.Tx) (uint64, error) {
			return s.saveLevel(ctx, tx, ref, msg.GetBaseRevision(), func(level *lgtmv1.Level) (*lgtmv1.Level, error) {
				documents := []*lgtmv1.HarnessDocument{}
				for _, document := range level.GetDocuments() {
					if document.GetHarness() != msg.GetHarness() {
						documents = append(documents, document)
					}
				}
				level.Documents = append(documents, &lgtmv1.HarnessDocument{Harness: msg.GetHarness(), Text: msg.GetText(), Mode: msg.GetMode()})
				return level, nil
			})
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.SaveDocumentResponse{Level: level}), nil
}

// SaveSkill saves a skill of a level with its files, which replace its earlier files.
func (s *Service) SaveSkill(ctx context.Context, req *connect.Request[lgtmv1.SaveSkillRequest]) (*connect.Response[lgtmv1.SaveSkillResponse], error) {
	msg := req.Msg
	ref, err := levelRef(msg.ProjectId, msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	skill := &lgtmv1.Skill{Name: msg.GetName(), Text: msg.GetText(), Files: msg.GetFiles(), Roles: msg.GetRoles()}
	if err := validateSkill(skill); err != nil {
		return nil, publicError(err)
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(skill)
	if err != nil {
		return nil, publicError(err)
	}
	fields := append(levelFields(ref, msg.GetBaseRevision()), encoded)
	// Preserve old fingerprints for ordinary saves. Clearing a restriction is a distinct intent.
	if msg.GetReplaceRoles() {
		fields = append(fields, []byte("replace_roles"))
	}
	level, err := s.saveAndRead(ctx, req.Header(), lgtmv1connect.AgentFilesServiceSaveSkillProcedure, ref, fields,
		func(ctx context.Context, tx *store.Tx) (uint64, error) {
			return s.saveLevel(ctx, tx, ref, msg.GetBaseRevision(), func(level *lgtmv1.Level) (*lgtmv1.Level, error) {
				if len(skillOf(level, skill.GetName()).GetRoles()) != 0 && len(skill.GetRoles()) == 0 && !msg.GetReplaceRoles() {
					return nil, invalid("Confirm that the skill should apply to all roles.")
				}
				level.Skills = append(withoutSkill(level.GetSkills(), skill.GetName()), skill)
				return level, nil
			})
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.SaveSkillResponse{Level: level}), nil
}

// RemoveSkill removes a skill of a level.
func (s *Service) RemoveSkill(ctx context.Context, req *connect.Request[lgtmv1.RemoveSkillRequest]) (*connect.Response[lgtmv1.RemoveSkillResponse], error) {
	msg := req.Msg
	ref, err := levelRef(msg.ProjectId, msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	if !skillName.MatchString(msg.GetName()) {
		return nil, publicError(invalid("A skill's name must be 1 to 64 lowercase letters, digits and dashes."))
	}
	fields := append(levelFields(ref, msg.GetBaseRevision()), []byte(msg.GetName()))
	level, err := s.saveAndRead(ctx, req.Header(), lgtmv1connect.AgentFilesServiceRemoveSkillProcedure, ref, fields,
		func(ctx context.Context, tx *store.Tx) (uint64, error) {
			return s.saveLevel(ctx, tx, ref, msg.GetBaseRevision(), func(level *lgtmv1.Level) (*lgtmv1.Level, error) {
				kept := withoutSkill(level.GetSkills(), msg.GetName())
				if len(kept) == len(level.GetSkills()) {
					return nil, errNoSkill
				}
				level.Skills = kept
				return level, nil
			})
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RemoveSkillResponse{Level: level}), nil
}

var (
	errNoSkill     = store.NewDomainError("The level has no skill of that name.")
	errRefusedSave = store.NewDomainError("The save was refused.")
)

func withoutSkill(skills []*lgtmv1.Skill, name string) []*lgtmv1.Skill {
	kept := make([]*lgtmv1.Skill, 0, len(skills))
	for _, skill := range skills {
		if skill.GetName() != name {
			kept = append(kept, skill)
		}
	}
	return kept
}

// RestoreLevelRevision saves an older revision of a level as its next revision.
func (s *Service) RestoreLevelRevision(ctx context.Context, req *connect.Request[lgtmv1.RestoreLevelRevisionRequest]) (*connect.Response[lgtmv1.RestoreLevelRevisionResponse], error) {
	msg := req.Msg
	ref, err := levelRef(msg.ProjectId, msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	fields := append(levelFields(ref, msg.GetBaseRevision()), []byte(strconv.FormatUint(msg.GetRevision(), 10)))
	level, err := s.saveAndRead(ctx, req.Header(), lgtmv1connect.AgentFilesServiceRestoreLevelRevisionProcedure, ref, fields,
		func(ctx context.Context, tx *store.Tx) (uint64, error) {
			return s.restoreRevision(ctx, tx, ref, msg.GetBaseRevision(), msg.GetRevision())
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RestoreLevelRevisionResponse{Level: level}), nil
}

// ListLevelHistory lists the revisions of a level, newest first.
func (s *Service) ListLevelHistory(ctx context.Context, req *connect.Request[lgtmv1.ListLevelHistoryRequest]) (*connect.Response[lgtmv1.ListLevelHistoryResponse], error) {
	ref, err := levelRef(req.Msg.ProjectId, req.Msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	var revisions []*lgtmv1.LevelRevision
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := checkLevelOwner(ctx, tx, ref); err != nil {
			return err
		}
		revisions, err = listHistory(ctx, tx, ref)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.ListLevelHistoryResponse{Revisions: revisions}), nil
}

// GetLevelRevision reads a level as it was at a revision.
func (s *Service) GetLevelRevision(ctx context.Context, req *connect.Request[lgtmv1.GetLevelRevisionRequest]) (*connect.Response[lgtmv1.GetLevelRevisionResponse], error) {
	ref, err := levelRef(req.Msg.ProjectId, req.Msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	var level *lgtmv1.Level
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := checkLevelOwner(ctx, tx, ref); err != nil {
			return err
		}
		level, err = readRevision(ctx, tx, ref, req.Msg.GetRevision())
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.GetLevelRevisionResponse{Level: level}), nil
}

// SetToolSecret stores a secret of tool servers in OpenBao.
func (s *Service) SetToolSecret(ctx context.Context, req *connect.Request[lgtmv1.SetToolSecretRequest]) (*connect.Response[lgtmv1.SetToolSecretResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	if err := validateSecret(msg.GetName(), msg.GetValue()); err != nil {
		return nil, publicError(err)
	}
	// The fingerprint names the secret only; a retry with the same key answers from the receipt.
	_, err = s.store.WriteOnce(ctx, receipt(key, lgtmv1connect.AgentFilesServiceSetToolSecretProcedure, []byte(msg.GetName())),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return []byte{}, s.storeSecret(ctx, tx, msg.GetName(), msg.GetValue())
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SetToolSecretResponse{}), nil
}

// RemoveToolSecret removes a secret that no document names.
func (s *Service) RemoveToolSecret(ctx context.Context, req *connect.Request[lgtmv1.RemoveToolSecretRequest]) (*connect.Response[lgtmv1.RemoveToolSecretResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	name := req.Msg.GetName()
	if !secretName.MatchString(name) {
		return nil, publicError(invalid("A secret's name must be 1 to 64 capital letters, digits and underscores."))
	}
	_, err = s.store.WriteOnce(ctx, receipt(key, lgtmv1connect.AgentFilesServiceRemoveToolSecretProcedure, []byte(name)),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return []byte{}, s.removeSecret(ctx, tx, name)
		})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.RemoveToolSecretResponse{}), nil
}

// SaveRoleText saves the owner's text of a role, or restores the shipped text.
func (s *Service) SaveRoleText(ctx context.Context, req *connect.Request[lgtmv1.SaveRoleTextRequest]) (*connect.Response[lgtmv1.SaveRoleTextResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	msg := req.Msg
	if _, err := roles.ShippedText(msg.GetRole()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errBadRole)
	}
	fields := [][]byte{[]byte(msg.GetRole().String()), {0}}
	if msg.Text != nil {
		if err := validateRoleText(msg.GetText()); err != nil {
			return nil, publicError(err)
		}
		fields[1] = append([]byte{1}, msg.GetText()...)
	}
	_, err = s.store.WriteOnce(ctx, receipt(key, lgtmv1connect.AgentFilesServiceSaveRoleTextProcedure, fields...),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return []byte{}, roles.SaveText(ctx, tx, msg.GetRole(), msg.Text)
		})
	if err != nil {
		return nil, publicError(err)
	}
	var texts []*lgtmv1.RoleText
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		texts, err = roles.ReadTexts(ctx, tx, msg.GetRole())
		return err
	})
	if err != nil || len(texts) != 1 {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.SaveRoleTextResponse{Role: texts[0]}), nil
}

// GetAgentSetup shows what the current start of an agent received.
func (s *Service) GetAgentSetup(ctx context.Context, req *connect.Request[lgtmv1.GetAgentSetupRequest]) (*connect.Response[lgtmv1.GetAgentSetupResponse], error) {
	if !validID(req.Msg.GetAgentId()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errBadID)
	}
	var reply *lgtmv1.GetAgentSetupResponse
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		reply, err = agentSetup(ctx, tx, req.Msg.GetAgentId())
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(reply), nil
}

// RestartChangedAgents marks every living agent whose setup changed to start again at its next
// idle moment.
func (s *Service) RestartChangedAgents(ctx context.Context, req *connect.Request[lgtmv1.RestartChangedAgentsRequest]) (*connect.Response[lgtmv1.RestartChangedAgentsResponse], error) {
	key, err := requestKey(req.Header())
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt(key, lgtmv1connect.AgentFilesServiceRestartChangedAgentsProcedure),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			marked, err := s.restartChanged(ctx, tx)
			if err != nil {
				return nil, err
			}
			return binary.BigEndian.AppendUint32(nil, marked), nil
		})
	if err != nil {
		return nil, publicError(err)
	}
	if len(reply) != 4 {
		return nil, connect.NewError(connect.CodeInternal, errInternal)
	}
	return connect.NewResponse(&lgtmv1.RestartChangedAgentsResponse{Marked: binary.BigEndian.Uint32(reply)}), nil
}

// ListRepositoryFileApprovals lists the contents of a repository's file that wait, that the owner
// approved, and that the owner refused.
func (s *Service) ListRepositoryFileApprovals(ctx context.Context, req *connect.Request[lgtmv1.ListRepositoryFileApprovalsRequest]) (*connect.Response[lgtmv1.ListRepositoryFileApprovalsResponse], error) {
	repositoryID := req.Msg.GetRepositoryId()
	if !validID(repositoryID) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errBadID)
	}
	var approvals []*lgtmv1.RepositoryFileApproval
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := checkLevelOwner(ctx, tx, LevelRef{RepositoryID: repositoryID}); err != nil {
			return err
		}
		var err error
		approvals, err = listApprovals(ctx, tx, repositoryID)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(&lgtmv1.ListRepositoryFileApprovalsResponse{Approvals: approvals}), nil
}

// ApproveRepositoryFile approves a content of a repository's file.
func (s *Service) ApproveRepositoryFile(ctx context.Context, req *connect.Request[lgtmv1.ApproveRepositoryFileRequest]) (*connect.Response[lgtmv1.ApproveRepositoryFileResponse], error) {
	if err := s.decideFile(ctx, req.Header(), lgtmv1connect.AgentFilesServiceApproveRepositoryFileProcedure,
		req.Msg.GetRepositoryId(), req.Msg.GetSha256(), true); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.ApproveRepositoryFileResponse{}), nil
}

// RefuseRepositoryFile refuses a content of a repository's file, or withdraws its approval.
func (s *Service) RefuseRepositoryFile(ctx context.Context, req *connect.Request[lgtmv1.RefuseRepositoryFileRequest]) (*connect.Response[lgtmv1.RefuseRepositoryFileResponse], error) {
	if err := s.decideFile(ctx, req.Header(), lgtmv1connect.AgentFilesServiceRefuseRepositoryFileProcedure,
		req.Msg.GetRepositoryId(), req.Msg.GetSha256(), false); err != nil {
		return nil, err
	}
	return connect.NewResponse(&lgtmv1.RefuseRepositoryFileResponse{}), nil
}

func (s *Service) decideFile(ctx context.Context, header http.Header, procedure, repositoryID string, hash []byte, approve bool) error {
	key, err := requestKey(header)
	if err != nil {
		return err
	}
	if !validID(repositoryID) {
		return connect.NewError(connect.CodeInvalidArgument, errBadID)
	}
	if len(hash) != sha256.Size {
		return connect.NewError(connect.CodeInvalidArgument, errBadHash)
	}
	_, err = s.store.WriteOnce(ctx, receipt(key, procedure, []byte(repositoryID), hash),
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			if err := checkLevelOwner(ctx, tx, LevelRef{RepositoryID: repositoryID}); err != nil {
				return nil, err
			}
			return []byte{}, decide(ctx, tx, repositoryID, hash, approve)
		})
	return publicError(err)
}

// publicError maps a failure to a code and a sentence. No sentence carries a secret's value.
func publicError(err error) error {
	var connectErr *connect.Error
	var refusal *ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &connectErr):
		return connectErr
	case errors.As(err, &refusal):
		return connect.NewError(connect.CodeInvalidArgument, errors.New(refusal.sentence))
	case errors.Is(err, errUnknownProject), errors.Is(err, errUnknownRepository), errors.Is(err, errNoAgent),
		errors.Is(err, errNoRevision), errors.Is(err, errNoSecret), errors.Is(err, errNoApproval), errors.Is(err, errNoSkill):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, errStale):
		return connect.NewError(connect.CodeAborted, errStale)
	case errors.Is(err, errTooLarge), errors.Is(err, errNotStarted), errors.Is(err, errSecretInUse), errors.Is(err, errTooManySecret):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errVault):
		return connect.NewError(connect.CodeUnavailable, errVault)
	case errors.Is(err, store.ErrInvalidRequestKey):
		return connect.NewError(connect.CodeInvalidArgument, store.ErrInvalidRequestKey)
	case errors.Is(err, store.ErrRequestKeyConflict):
		return connect.NewError(connect.CodeAlreadyExists, store.ErrRequestKeyConflict)
	case errors.Is(err, store.ErrRequestFingerprintUnavailable):
		return connect.NewError(connect.CodeFailedPrecondition, store.ErrRequestFingerprintUnavailable)
	}
	if public := publicerr.Of(err); public != nil {
		return public
	}
	return connect.NewError(connect.CodeInternal, errInternal)
}
