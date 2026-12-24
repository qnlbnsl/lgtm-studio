package agentfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// memorySecrets is the tests' OpenBao: it keeps each secret by its path.
type memorySecrets struct {
	mu     sync.Mutex
	values map[string][]byte
}

func (m *memorySecrets) WriteSecret(_ context.Context, name string, value []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.values[name] = bytes.Clone(value)
	return nil
}

func (m *memorySecrets) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	value, ok := m.values[name]
	return bytes.Clone(value), ok, nil
}

func (m *memorySecrets) DeleteSecret(_ context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.values, name)
	return nil
}

type fixture struct {
	db      *store.Store
	service *Service
	secrets *memorySecrets
	machine string
	keys    int
}

// project is a stored repository with one project and the project's lead.
type project struct {
	repository, id, agent, start, run string
}

func newFixture(t *testing.T, schema string) *fixture {
	t.Helper()
	db := migrated.NewStore(t, schema, machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), roles.Migrations(), changes.Migrations(), Migrations())
	secrets := &memorySecrets{values: map[string][]byte{}}
	f := &fixture{db: db, secrets: secrets, machine: newID(t),
		service: NewService(Options{Store: db, Secrets: secrets})}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id)
VALUES ($1, $2, 'host', 'Workbench', 'approved', 1, 'token')`, f.machine, make([]byte, 32))
		return err
	})
	return f
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := store.NewID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) write(t *testing.T, write func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := f.db.Write(t.Context(), write); err != nil {
		var database *store.Error
		if errors.As(err, &database) {
			t.Fatalf("The write failed: %v (state %s, constraint %q)", err, database.SQLState, database.Constraint)
		}
		t.Fatalf("The write failed: %v", err)
	}
}

// addProject stores a repository, or uses the given one, with a project and its working lead.
func (f *fixture) addProject(t *testing.T, repository, harness string) project {
	t.Helper()
	p := project{repository: repository, id: newID(t), agent: newID(t), start: newID(t), run: newID(t)}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if p.repository == "" {
			p.repository = newID(t)
			if _, err := tx.Exec(ctx, `
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'repo', 'main', false)`, p.repository); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Project', 'goal')`, p.id, p.repository, newID(t), f.machine, p.agent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, run_id,
    active_turn, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ($1, $2, $3, 'Project lead', $4, 3, 'working', $5, $6, 1, 1, true, 1, 1, 1)`,
			p.agent, p.id, f.machine, harness, p.start, p.run)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text) VALUES ($1, 1, 1, now(), 1, 'user', 'goal')`, p.agent)
		return err
	})
	return p
}

func request[T any](f *fixture, msg *T) *connect.Request[T] {
	f.keys++
	req := connect.NewRequest(msg)
	req.Header().Set(store.RequestKeyHeader, fmt.Sprintf("key-%d", f.keys))
	return req
}

func requireCode(t *testing.T, err error, code connect.Code) {
	t.Helper()
	if connect.CodeOf(err) != code {
		t.Fatalf("The call returned %v, want the code %s.", err, code)
	}
}

func (f *fixture) saveText(t *testing.T, ref LevelRef, base uint64, text string, mode lgtmv1.LevelMode) *lgtmv1.Level {
	t.Helper()
	reply, err := f.service.SaveText(t.Context(), request(f, ref.textRequest(base, text, mode)))
	if err != nil {
		t.Fatalf("SaveText(%s) failed: %v", ref.key(), err)
	}
	return reply.Msg.GetLevel()
}

func (r LevelRef) textRequest(base uint64, text string, mode lgtmv1.LevelMode) *lgtmv1.SaveTextRequest {
	msg := &lgtmv1.SaveTextRequest{BaseRevision: base, Text: text, Mode: mode}
	msg.ProjectId, msg.RepositoryId = r.ids()
	return msg
}

func (r LevelRef) ids() (*string, *string) {
	var projectID, repositoryID *string
	if r.ProjectID != "" {
		projectID = &r.ProjectID
	}
	if r.RepositoryID != "" {
		repositoryID = &r.RepositoryID
	}
	return projectID, repositoryID
}

func (f *fixture) plan(t *testing.T, projectID, harness string) *StartPlan {
	t.Helper()
	var plan *StartPlan
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		plan, err = PlanStart(ctx, tx, projectID, harness, lgtmv1.AgentRole_AGENT_ROLE_PROJECT_LEAD)
		return err
	})
	if err != nil {
		t.Fatalf("PlanStart failed: %v", err)
	}
	return plan
}

// The text of the levels adds or replaces in the order global, repository, project, and a save
// reaches the next start's composition (rules 11, 12 and 17).
func TestLevelsAddAndReplaceTheirTexts(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_levels_text")
	p := f.addProject(t, "", HarnessClaude)
	global := LevelRef{}
	repository := LevelRef{RepositoryID: p.repository}
	own := LevelRef{ProjectID: p.id}

	level := f.saveText(t, global, 0, "Global rule.", lgtmv1.LevelMode_LEVEL_MODE_UNSPECIFIED)
	if level.GetRevision() != 1 || level.GetText() != "Global rule." {
		t.Fatalf("The global level is %v, want revision 1 with its text.", level)
	}
	f.saveText(t, repository, 0, "Repository rule.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	f.saveText(t, own, 0, "Project rule.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	if got, want := f.plan(t, p.id, HarnessClaude).guardrail, "Global rule.\n\nRepository rule.\n\nProject rule."; got != want {
		t.Fatalf("The guardrail text is %q, want %q.", got, want)
	}
	f.saveText(t, own, 1, "Only this.", lgtmv1.LevelMode_LEVEL_MODE_REPLACE)
	if got := f.plan(t, p.id, HarnessClaude).guardrail; got != "Only this." {
		t.Fatalf("The replaced guardrail text is %q.", got)
	}
	// An agent of an unknown project gets the global level alone.
	if got := f.plan(t, newID(t), HarnessClaude).guardrail; got != "Global rule." {
		t.Fatalf("An unknown project's guardrail text is %q.", got)
	}
}

// A save names the revision it read; a save over a newer revision is refused, and a level of an
// unknown project or repository is not found.
func TestLevelSavesCheckRevisionAndOwner(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_levels_stale")
	p := f.addProject(t, "", HarnessCodex)
	own := LevelRef{ProjectID: p.id}
	f.saveText(t, own, 0, "First.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	_, err := f.service.SaveText(t.Context(), request(f, own.textRequest(0, "Second.", lgtmv1.LevelMode_LEVEL_MODE_ADD)))
	requireCode(t, err, connect.CodeAborted)

	unknown := LevelRef{ProjectID: newID(t)}
	_, err = f.service.SaveText(t.Context(), request(f, unknown.textRequest(0, "x", lgtmv1.LevelMode_LEVEL_MODE_ADD)))
	requireCode(t, err, connect.CodeNotFound)
	unknown = LevelRef{RepositoryID: newID(t)}
	_, err = f.service.SaveText(t.Context(), request(f, unknown.textRequest(0, "x", lgtmv1.LevelMode_LEVEL_MODE_ADD)))
	requireCode(t, err, connect.CodeNotFound)

	both := &lgtmv1.SaveTextRequest{Text: "x"}
	both.ProjectId, both.RepositoryId = &p.id, &p.repository
	_, err = f.service.SaveText(t.Context(), request(f, both))
	requireCode(t, err, connect.CodeInvalidArgument)
}

// A document that sets a key of LGTM Studio is refused with the key's path, and a valid one is
// merged into the agent files of the harness, with LGTM Studio's keys shown read-only.
func TestDocumentsAreCheckedAndMerged(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_levels_documents")
	p := f.addProject(t, "", HarnessClaude)
	own := LevelRef{ProjectID: p.id}
	projectID := p.id
	_, err := f.service.SaveDocument(t.Context(), request(f, &lgtmv1.SaveDocumentRequest{
		ProjectId: &projectID, Harness: HarnessClaude, Text: `{"model":"opus"}`,
	}))
	requireCode(t, err, connect.CodeInvalidArgument)
	if !strings.Contains(err.Error(), "Reserved by LGTM Studio: model") {
		t.Fatalf("The refusal %q does not name the key.", err)
	}

	reply, err := f.service.SaveDocument(t.Context(), request(f, &lgtmv1.SaveDocumentRequest{
		ProjectId: &projectID, Harness: HarnessClaude, Mode: lgtmv1.LevelMode_LEVEL_MODE_ADD,
		Text: `{"permissions":{"allow":["Bash(ls)"]},"mcpServers":{"docs":{"command":"docs"}}}`,
	}))
	if err != nil {
		t.Fatalf("SaveDocument failed: %v", err)
	}
	if len(reply.Msg.GetLevel().GetFixed()) == 0 {
		t.Fatal("The level does not show LGTM Studio's keys.")
	}
	plan := f.plan(t, own.ProjectID, HarnessClaude)
	paths := map[string]string{}
	for _, file := range plan.files {
		paths[file.GetPath()] = string(file.GetContent())
	}
	if !strings.Contains(paths["settings.json"], `"Bash(ls)"`) || strings.Contains(paths["settings.json"], "mcpServers") {
		t.Fatalf("settings.json is %q.", paths["settings.json"])
	}
	if !strings.Contains(paths["mcp.json"], `"docs"`) {
		t.Fatalf("mcp.json is %q.", paths["mcp.json"])
	}
	if len(plan.filesHash) != 32 {
		t.Fatal("The plan has no hash of its files.")
	}
}

// A level whose agent files would pass 1 MiB for a project is refused (rule 22).
func TestCompositionLargerThanOneMebibyteIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_levels_size")
	p := f.addProject(t, "", HarnessClaude)
	projectID, repositoryID := p.id, p.repository
	big := bytes.Repeat([]byte("a"), MaxSkillFileBytes)
	skill := func(name string) *lgtmv1.SaveSkillRequest {
		files := []*lgtmv1.SkillFile{}
		for i := range 3 {
			files = append(files, &lgtmv1.SkillFile{Path: fmt.Sprintf("part-%d.txt", i), Content: big})
		}
		return &lgtmv1.SaveSkillRequest{Name: name, Text: "---\nname: " + name + "\ndescription: Big.\n---\nBody.\n", Files: files}
	}
	var refused error
	var base [2]uint64
	for i := range 8 {
		msg := skill(fmt.Sprintf("big-%d", i))
		if i%2 == 0 {
			msg.RepositoryId, msg.BaseRevision = &repositoryID, base[0]
		} else {
			msg.ProjectId, msg.BaseRevision = &projectID, base[1]
		}
		reply, err := f.service.SaveSkill(t.Context(), request(f, msg))
		if err != nil {
			refused = err
			break
		}
		base[i%2] = reply.Msg.GetLevel().GetRevision()
	}
	requireCode(t, refused, connect.CodeFailedPrecondition)
}

func TestSkillIsSentOnlyToAssignedWorkers(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_skill_roles")
	p := f.addProject(t, "", HarnessClaude)
	const reviewer = lgtmv1.AgentRole_AGENT_ROLE_REVIEWER
	msg := &lgtmv1.SaveSkillRequest{Name: "check", Text: "---\nname: check\ndescription: >-\n  Review work.\n---\n" + strings.Repeat("a", 90000), Roles: []lgtmv1.AgentRole{reviewer}, Files: []*lgtmv1.SkillFile{{Path: "references/check.md", Content: []byte("example")}}}
	reply, err := f.service.SaveSkill(t.Context(), request(f, msg))
	if err != nil {
		t.Fatal(err)
	}
	level := reply.Msg.GetLevel()
	if !level.SupportsSkillRoles || level.Skills[0].Roles[0] != reviewer {
		t.Fatal("missing role restriction")
	}
	for _, role := range []lgtmv1.AgentRole{reviewer, lgtmv1.AgentRole_AGENT_ROLE_BUILDER, lgtmv1.AgentRole_AGENT_ROLE_UNSPECIFIED} {
		err = f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			plan, err := PlanStart(ctx, tx, p.id, HarnessClaude, role)
			if err != nil {
				return err
			}
			found := 0
			for _, file := range plan.files {
				if strings.Contains(file.Path, "skills/check/") {
					found++
				}
			}
			if (role == reviewer && found != 2) || (role != reviewer && found != 0) {
				return fmt.Errorf("%s got %d files", role, found)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	msg.BaseRevision = level.Revision
	for _, invalid := range [][]lgtmv1.AgentRole{nil, {0}, {100}, {reviewer, reviewer}} {
		msg.Roles = invalid
		_, err = f.service.SaveSkill(t.Context(), request(f, msg))
		requireCode(t, err, connect.CodeInvalidArgument)
	}
	msg.Roles = nil
	msg.ReplaceRoles = true
	clearRoles := request(f, msg)
	if _, err = f.service.SaveSkill(t.Context(), clearRoles); err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.SaveSkill(t.Context(), clearRoles); err != nil {
		t.Fatalf("Retrying the same role change failed: %v", err)
	}
	clearRoles.Msg.ReplaceRoles = false
	_, err = f.service.SaveSkill(t.Context(), clearRoles)
	requireCode(t, err, connect.CodeAlreadyExists)
}
