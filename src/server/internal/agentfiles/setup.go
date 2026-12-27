package agentfiles

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// StartPlan is the composition of one start: the guardrail text that follows the role's text, the
// agent files of the harness with their hash, the secrets they reference, and the contents of the
// repository file that the owner approved (rules 17, 18, 21 and 34a). A plan is made in the write
// that stores the start, so a later change does not reach it (rule 37).
type StartPlan struct {
	target      *lgtmv1.ContextTarget
	repository  string
	harness     string
	guardrail   string
	files       []*linkv1.AgentFile
	filesHash   []byte
	composition []byte
	secrets     []SecretReference
	approved    [][]byte
}

// PlanStart composes the start of an agent of the project on the harness. A harness without
// documents gets no files.
func PlanStart(ctx context.Context, q machines.Querier, projectID, harness string, role lgtmv1.AgentRole) (*StartPlan, error) {
	repositoryID, err := repositoryOf(ctx, q, projectID)
	if err != nil {
		return nil, err
	}
	// An agent without a project of a known repository gets the global level alone (rule 17).
	project := ""
	if repositoryID != "" {
		project = projectID
	}
	levels, err := levelsFor(ctx, q, repositoryID, project, LevelRef{}, nil)
	if err != nil {
		return nil, err
	}
	composition, err := combine(levels...)
	if err != nil {
		return nil, err
	}
	// Apply the restriction after combining levels. A nearer restricted skill
	// must never reveal a shadowed version from a broader level.
	for name, skill := range composition.Skills {
		if len(skill.GetRoles()) != 0 && !slices.Contains(skill.GetRoles(), role) {
			delete(composition.Skills, name)
		}
	}
	plan := &StartPlan{repository: repositoryID, harness: harness, guardrail: composition.Text}
	plan.files, plan.secrets = composition.files(harness)
	if plan.files != nil {
		plan.filesHash = FilesHash(plan.files)
	}
	plan.composition = compositionHash(plan.guardrail, plan.filesHash, plan.secrets)
	if plan.approved, err = approvedContents(ctx, q, repositoryID); err != nil {
		return nil, err
	}
	return plan, nil
}

// Apply puts the plan into a start: the hash of the files and the approved contents into the
// command, and the guardrail text after the role's text into the instructions.
func (p *StartPlan) Apply(start *linkv1.StartAgent, instructions roles.Instructions) (roles.Instructions, error) {
	if p == nil {
		return instructions, nil
	}
	start.FilesSha256 = bytes.Clone(p.filesHash)
	start.ApprovedRepositoryFiles = nil
	for _, hash := range p.approved {
		start.ApprovedRepositoryFiles = append(start.ApprovedRepositoryFiles, bytes.Clone(hash))
	}
	if instructions.Text == "" {
		return instructions, nil
	}
	composed, err := instructions.WithGuardrail(p.guardrail)
	if err != nil {
		return roles.Instructions{}, err
	}
	start.InstructionsSha256 = composed.Hash()
	return composed, nil
}

// Starts serves the role library's starts (roles.StartSetup): it plans a start's files, and
// records their hash with Record when the start is saved.
type Starts struct {
	Record        FilesRecorder
	ContextScopes func(context.Context, roles.Querier, string, string) ([]*lgtmv1.ScopedModelOverrides, error)
}

var _ roles.StartSetup = Starts{}

// PlanStart composes the start of an agent of the project on the harness.
func (s Starts) PlanStart(ctx context.Context, q roles.Querier, projectID, harness string, role lgtmv1.AgentRole) (roles.StartPlan, error) {
	plan, err := PlanStart(ctx, q, projectID, harness, role)
	if err != nil {
		return nil, err
	}
	p := recordedPlan{StartPlan: plan, record: s.Record}
	if s.ContextScopes != nil && (harness == HarnessClaude || harness == HarnessCodex) {
		p.managed = true
		p.scopes, err = s.ContextScopes(ctx, q, projectID, plan.repository)
		if err != nil {
			return nil, err
		}
	}
	return p, nil
}

// SetupRenewed reports and forgets the mark of "Restart changed agents".
func (Starts) SetupRenewed(ctx context.Context, tx *store.Tx, agentID string) (bool, error) {
	return SetupRenewed(ctx, tx, agentID)
}

// recordedPlan is a plan that records its hash with the link when it is saved.
type recordedPlan struct {
	*StartPlan
	managed bool
	scopes  []*lgtmv1.ScopedModelOverrides
	record  FilesRecorder
}

func (p recordedPlan) Save(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) error {
	return p.StartPlan.Save(ctx, tx, p.record, machineID, agentID, startID)
}

// FilesRecorder records the hash of a start's files for the link's check of GetStartFiles.
type FilesRecorder func(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, hash []byte) error

// Save stores the plan as the setup of the agent's latest start, in the write that stores the
// start (rule 21). It replaces the setup of the agent's earlier start.
func (p *StartPlan) Save(ctx context.Context, tx *store.Tx, record FilesRecorder, machineID, agentID, startID string) error {
	if p == nil || p.files == nil {
		_, err := tx.Exec(ctx, "DELETE FROM agent_start_setups WHERE agent_id = $1", agentID)
		return err
	}
	data, err := proto.MarshalOptions{Deterministic: true}.Marshal(&linkv1.GetStartFilesResponse{Files: p.files})
	if err != nil {
		return err
	}
	var target []byte
	if p.target != nil {
		target, err = proto.Marshal(p.target)
		if err != nil {
			return err
		}
	}
	names := make([]string, 0, len(p.secrets))
	for _, secret := range p.secrets {
		names = append(names, secret.Name)
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_start_setups (agent_id, machine_id, start_id, harness, files, files_sha256, composition_sha256, secrets, composed_at, context_target)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, clock_timestamp(), $9)
ON CONFLICT (agent_id) DO UPDATE SET machine_id = EXCLUDED.machine_id, start_id = EXCLUDED.start_id,
    harness = EXCLUDED.harness, files = EXCLUDED.files, files_sha256 = EXCLUDED.files_sha256,
    composition_sha256 = EXCLUDED.composition_sha256, secrets = EXCLUDED.secrets, context_target = EXCLUDED.context_target,
    composed_at = EXCLUDED.composed_at, repository_file = NULL, files_applied = false`,
		agentID, machineID, startID, p.harness, data, p.filesHash, p.composition, names, target); err != nil {
		return err
	}
	if record != nil {
		if err := record(ctx, tx, machineID, agentID, startID, p.filesHash); err != nil {
			return err
		}
	}
	return recordAgentsChanged(tx)
}

// storedSetup is the setup of an agent's latest start.
type storedSetup struct {
	machineID, startID, harness string
	files                       []*linkv1.AgentFile
	filesHash, composition      []byte
	secrets                     []string
	composedAt                  time.Time
	repositoryFile              []byte
	toolGuide                   string
	filesApplied                bool
}

func readSetup(ctx context.Context, q machines.Querier, agentID string) (storedSetup, bool, error) {
	var s storedSetup
	var data []byte
	err := q.QueryRow(ctx, `
SELECT machine_id, start_id, harness, files, files_sha256, composition_sha256, secrets, composed_at, repository_file, files_applied, tool_guide
FROM agent_start_setups WHERE agent_id = $1`, agentID).Scan(&s.machineID, &s.startID, &s.harness, &data,
		&s.filesHash, &s.composition, &s.secrets, &s.composedAt, &s.repositoryFile, &s.filesApplied, &s.toolGuide)
	if errors.Is(err, pgx.ErrNoRows) {
		return storedSetup{}, false, nil
	}
	if err != nil {
		return storedSetup{}, false, err
	}
	files := &linkv1.GetStartFilesResponse{}
	if err := proto.Unmarshal(data, files); err != nil {
		return storedSetup{}, false, err
	}
	s.files = files.GetFiles()
	return s, true, nil
}

var errNoStartFiles = errors.New("The start has no stored agent files.")

// GetStartFiles answers the call beside the stream for the Link part, one page at a time. Link has
// checked the token, the machine and that the start is the agent's current one, and it checks the
// files of the last page against the start's hash.
func GetStartFiles(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetStartFilesRequest) (*linkv1.GetStartFilesResponse, error) {
	setup, found, err := readSetup(ctx, tx, req.GetAgentId())
	if err != nil {
		return nil, err
	}
	if !found || setup.startID != req.GetStartId() || setup.machineID != machineID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoStartFiles)
	}
	split := pages(setup.files)
	if int(req.GetPage()) >= len(split) {
		return nil, connect.NewError(connect.CodeOutOfRange, errors.New("The start's files have no such page."))
	}
	return &linkv1.GetStartFilesResponse{Files: split[req.GetPage()], Pages: uint32(len(split))}, nil
}

// StartFilesHash returns the hash of all the stored files of a start, for Link's check.
func StartFilesHash(ctx context.Context, tx *store.Tx, machineID, agentID, startID string) ([]byte, bool, error) {
	setup, found, err := readSetup(ctx, tx, agentID)
	if err != nil || !found || setup.startID != startID || setup.machineID != machineID {
		return nil, false, err
	}
	return FilesHash(setup.files), true, nil
}

// GetStartSecrets answers the call beside the stream that hands a start's secrets to its machine
// (rule 15e). The reply is never stored or logged.
func (s *Service) GetStartSecrets(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.GetStartSecretsRequest) (*linkv1.GetStartSecretsResponse, error) {
	setup, found, err := readSetup(ctx, tx, req.GetAgentId())
	if err != nil {
		return nil, err
	}
	if !found || setup.startID != req.GetStartId() || setup.machineID != machineID {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errNoStartFiles)
	}
	reply := &linkv1.GetStartSecretsResponse{}
	for _, name := range setup.secrets {
		if s.secrets == nil {
			return nil, connect.NewError(connect.CodeUnavailable, errVault)
		}
		value, ok, err := s.secrets.ReadSecret(ctx, secretPath(name))
		if err != nil {
			return nil, connect.NewError(connect.CodeUnavailable, errVault)
		}
		if !ok {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("A secret that the start names is gone."))
		}
		reply.Secrets = append(reply.Secrets, &linkv1.StartSecret{Variable: secretVariable(name), Value: string(value)})
	}
	return reply, nil
}

// changedSince reports whether a composition made now differs from the one of the agent's
// latest start (rule 38).
func changedSince(ctx context.Context, q machines.Querier, agentID string, setup storedSetup) (bool, error) {
	var projectID string
	var role int32
	// Side conversations use builder instructions for storage only.
	if err := q.QueryRow(ctx, `SELECT a.project_id, CASE WHEN a.role = 'project_chat' THEN 0 ELSE COALESCE(i.role, 0) END
 FROM agents a LEFT JOIN role_instructions i ON i.agent_id=a.id AND i.start_id=a.start_id WHERE a.id = $1`, agentID).Scan(&projectID, &role); err != nil {
		return false, err
	}
	plan, err := PlanStart(ctx, q, projectID, setup.harness, lgtmv1.AgentRole(role))
	if err != nil {
		return false, err
	}
	return !bytes.Equal(plan.composition, setup.composition), nil
}

// changedAgents returns the living agents whose Setup shows "Changed since this start" (rule
// 38e). A stopped or failed agent is not living.
func changedAgents(ctx context.Context, q machines.Querier) ([]string, error) {
	rows, err := q.Query(ctx, `
SELECT a.id FROM agents a JOIN agent_start_setups s ON s.agent_id = a.id AND s.start_id = a.start_id
WHERE a.state IN ('starting', 'working', 'idle') ORDER BY a.id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var changed []string
	for _, id := range ids {
		setup, found, err := readSetup(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		differs, err := changedSince(ctx, q, id, setup)
		if err != nil {
			return nil, err
		}
		if differs {
			changed = append(changed, id)
		}
	}
	return changed, nil
}

// agentSetup reads what the current start of an agent received (GetAgentSetup). A file that is
// not valid UTF-8 shows as empty text, and a secret shows as its reference.
func agentSetup(ctx context.Context, q machines.Querier, agentID string) (*lgtmv1.GetAgentSetupResponse, error) {
	var startID *string
	err := q.QueryRow(ctx, "SELECT start_id FROM agents WHERE id = $1", agentID).Scan(&startID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoAgent
	}
	if err != nil {
		return nil, err
	}
	setup, found, err := readSetup(ctx, q, agentID)
	if err != nil {
		return nil, err
	}
	if startID == nil || !found || setup.startID != *startID {
		return nil, errNotStarted
	}
	reply := &lgtmv1.GetAgentSetupResponse{StartId: setup.startID, ComposedAt: timestamppb.New(setup.composedAt),
		MachineId: setup.machineID, FilesSha256: setup.filesHash, FilesApplied: setup.filesApplied,
		Fixed: fixedStartFiles(setup.harness)}
	err = q.QueryRow(ctx, "SELECT text FROM role_instructions WHERE agent_id = $1 AND start_id = $2", agentID, setup.startID).
		Scan(&reply.Instructions)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	// The runner put its guide to the tools after these instructions.
	if setup.toolGuide != "" {
		reply.Instructions = strings.TrimPrefix(reply.Instructions+"\n\n"+setup.toolGuide, "\n\n")
	}
	for _, file := range setup.files {
		text := ""
		if utf8.Valid(file.GetContent()) {
			text = string(file.GetContent())
		}
		reply.Files = append(reply.Files, &lgtmv1.StartFile{Path: file.GetPath(), Text: text})
	}
	if setup.repositoryFile != nil {
		file := &lgtmv1.RepositoryFile{}
		if err := proto.Unmarshal(setup.repositoryFile, file); err != nil {
			return nil, err
		}
		reply.RepositoryFile = file
	}
	if reply.ChangedSince, err = changedSince(ctx, q, agentID, setup); err != nil {
		return nil, err
	}
	return reply, nil
}
