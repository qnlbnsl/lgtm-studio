package agentfiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// saveStart stores the plan as the setup of the project lead's current start, and returns the
// hash that the link recorded.
func (f *fixture) saveStart(t *testing.T, p project, plan *StartPlan) []byte {
	t.Helper()
	var recorded []byte
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return plan.Save(ctx, tx, func(_ context.Context, _ *store.Tx, machineID, agentID, startID string, hash []byte) error {
			if machineID != f.machine || agentID != p.agent || startID != p.start {
				return fmt.Errorf("the recorder received %s, %s, %s", machineID, agentID, startID)
			}
			recorded = bytes.Clone(hash)
			return nil
		}, f.machine, p.agent, p.start)
	})
	return recorded
}

func (f *fixture) startFiles(t *testing.T, machineID string, p project, page uint32) (*linkv1.GetStartFilesResponse, error) {
	t.Helper()
	// The store passes only its domain errors out of a write, and the link keeps the handler's
	// own error, so the helper keeps it beside the write too.
	var reply *linkv1.GetStartFilesResponse
	var handlerErr error
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		reply, handlerErr = GetStartFiles(ctx, tx, machineID, &linkv1.GetStartFilesRequest{AgentId: p.agent, StartId: p.start, Page: page})
		return nil
	})
	return reply, handlerErr
}

// The files of a start of 600 KiB come in three pages of whole files, and together they have the
// hash that the start carries (rules 21 and 22, check H15).
func TestStartFilesComeInPagesWithTheirHash(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_setup_pages")
	p := f.addProject(t, "", HarnessCodex)
	projectID := p.id
	base := uint64(0)
	for i := range 3 {
		files := []*lgtmv1.SkillFile{}
		for j := range 4 {
			files = append(files, &lgtmv1.SkillFile{Path: fmt.Sprintf("part-%d.txt", j), Content: bytes.Repeat([]byte{'a' + byte(i)}, 50<<10)})
		}
		name := fmt.Sprintf("skill-%d", i)
		reply, err := f.service.SaveSkill(t.Context(), request(f, &lgtmv1.SaveSkillRequest{ProjectId: &projectID, BaseRevision: base,
			Name: name, Text: "---\nname: " + name + "\ndescription: Pages.\n---\nBody.\n", Files: files}))
		if err != nil {
			t.Fatalf("SaveSkill failed: %v", err)
		}
		base = reply.Msg.GetLevel().GetRevision()
	}
	plan := f.plan(t, p.id, HarnessCodex)
	start := &linkv1.StartAgent{}
	if _, err := plan.Apply(start, roles.Instructions{}); err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	recorded := f.saveStart(t, p, plan)
	if !bytes.Equal(recorded, start.GetFilesSha256()) || len(recorded) != sha256.Size {
		t.Fatalf("The link recorded %x, and the start carries %x.", recorded, start.GetFilesSha256())
	}

	var all []*linkv1.AgentFile
	first, err := f.startFiles(t, f.machine, p, 0)
	if err != nil {
		t.Fatalf("GetStartFiles failed: %v", err)
	}
	if first.GetPages() != 3 {
		t.Fatalf("The files come in %d pages, want 3.", first.GetPages())
	}
	for page := range first.GetPages() {
		reply, err := f.startFiles(t, f.machine, p, page)
		if err != nil {
			t.Fatalf("GetStartFiles(%d) failed: %v", page, err)
		}
		size := 0
		for _, file := range reply.GetFiles() {
			size += len(file.GetContent())
		}
		if size > MaxPageBytes {
			t.Fatalf("Page %d holds %d bytes.", page, size)
		}
		all = append(all, reply.GetFiles()...)
	}
	if !bytes.Equal(FilesHash(all), start.GetFilesSha256()) {
		t.Fatal("The pages together do not have the start's hash.")
	}

	_, err = f.startFiles(t, f.machine, p, 3)
	requireCode(t, err, connect.CodeOutOfRange)
	_, err = f.startFiles(t, newID(t), p, 0)
	requireCode(t, err, connect.CodeFailedPrecondition)
}

// The guardrail text follows the role's text after a blank line, and the instructions' hash
// follows the composed text (rule 17).
func TestGuardrailFollowsTheRoleText(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_setup_guardrail")
	p := f.addProject(t, "", HarnessClaude)
	f.saveText(t, LevelRef{ProjectID: p.id}, 0, "Never push to main.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	plan := f.plan(t, p.id, HarnessClaude)
	start := &linkv1.StartAgent{}
	role := roles.Instructions{Text: "You build."}
	composed, err := plan.Apply(start, role)
	if err != nil {
		t.Fatalf("Apply failed: %v", err)
	}
	if composed.Text != "You build.\n\nNever push to main." {
		t.Fatalf("The composed text is %q.", composed.Text)
	}
	if sum := sha256.Sum256([]byte(composed.Text)); !bytes.Equal(start.GetInstructionsSha256(), sum[:]) {
		t.Fatal("The start's instructions hash is not the composed text's.")
	}
	// A harness without files of its own gets no files and no hash.
	if unknown := f.plan(t, p.id, "stand-in"); unknown.files != nil || unknown.filesHash != nil {
		t.Fatalf("A harness without documents has files %v.", unknown.files)
	}
}

// Setup shows what the current start received, and says when a save since then changes it (rules
// 38 and 38e).
func TestAgentSetupShowsTheStartAndItsChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_setup_changed")
	p := f.addProject(t, "", HarnessClaude)
	projectID := p.id
	if _, err := f.service.SaveDocument(t.Context(), request(f, &lgtmv1.SaveDocumentRequest{ProjectId: &projectID,
		Harness: HarnessClaude, Mode: lgtmv1.LevelMode_LEVEL_MODE_ADD, Text: `{"permissions":{"allow":["Bash(ls)"]}}`})); err != nil {
		t.Fatalf("SaveDocument failed: %v", err)
	}
	f.saveStart(t, p, f.plan(t, p.id, HarnessClaude))

	setup, err := f.service.GetAgentSetup(t.Context(), request(f, &lgtmv1.GetAgentSetupRequest{AgentId: p.agent}))
	if err != nil {
		t.Fatalf("GetAgentSetup failed: %v", err)
	}
	if setup.Msg.GetStartId() != p.start || setup.Msg.GetChangedSince() || len(setup.Msg.GetFiles()) == 0 || len(setup.Msg.GetFixed()) == 0 {
		t.Fatalf("The setup is %v.", setup.Msg)
	}

	f.saveText(t, LevelRef{}, 0, "A new global rule.", lgtmv1.LevelMode_LEVEL_MODE_UNSPECIFIED)
	setup, err = f.service.GetAgentSetup(t.Context(), request(f, &lgtmv1.GetAgentSetupRequest{AgentId: p.agent}))
	if err != nil || !setup.Msg.GetChangedSince() {
		t.Fatalf("After a save the setup is %v, %v; want it changed.", setup, err)
	}

	_, err = f.service.GetAgentSetup(t.Context(), request(f, &lgtmv1.GetAgentSetupRequest{AgentId: newID(t)}))
	requireCode(t, err, connect.CodeNotFound)
}

func TestManagedFilesReceiptMatchesOnlyTheCurrentStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_setup_delivery")
	for _, harness := range Harnesses {
		t.Run(harness, func(t *testing.T) {
			// Serial. The cases share the file setup fixture.
			p := f.addProject(t, "", harness)
			plan := f.plan(t, p.id, harness)
			hash := f.saveStart(t, p, plan)
			check := func(want bool) {
				t.Helper()
				got, err := f.service.GetAgentSetup(t.Context(), request(f, &lgtmv1.GetAgentSetupRequest{AgentId: p.agent}))
				if err != nil {
					t.Fatal(err)
				}
				if got.Msg.MachineId != f.machine || got.Msg.StartId != p.start || !bytes.Equal(got.Msg.FilesSha256, hash) || got.Msg.FilesApplied != want {
					t.Fatalf("Unexpected setup for %s, applied = %v, want %v", got.Msg.StartId, got.Msg.FilesApplied, want)
				}
			}
			run := p.run
			report := func(machine, start string, digest []byte) {
				t.Helper()
				event := &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
					AgentId: p.agent, StartId: start, RunId: run, AppliedFilesSha256: digest,
				}}}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ObserveAgentStarted(ctx, tx, machine, event)
				})
			}
			check(false)
			report(newID(t), p.start, hash)
			report(f.machine, newID(t), hash)
			report(f.machine, p.start, make([]byte, sha256.Size))
			report(f.machine, p.start, hash[:4])
			report(f.machine, p.start, nil)
			run = newID(t)
			report(f.machine, p.start, hash)
			run = p.run
			check(false)
			report(f.machine, p.start, hash)
			report(f.machine, p.start, hash)
			report(f.machine, p.start, nil)
			check(true)

			// A second start needs its own receipt even for the same revision.
			previous := p.start
			p.start = newID(t)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE agents SET start_id = $1 WHERE id = $2", p.start, p.agent)
				return err
			})
			f.saveStart(t, p, plan)
			report(f.machine, previous, hash)
			check(false)
			report(f.machine, p.start, hash)
			check(true)
		})
	}
}

func TestAntigravitySetupOnlyShowsInstallableSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_antigravity_settings")
	p := f.addProject(t, "", HarnessAntigravity)
	_, err := f.service.SaveDocument(t.Context(), request(f, &lgtmv1.SaveDocumentRequest{
		Harness: HarnessAntigravity, Text: `{"theme":"dark"}`,
	}))
	requireCode(t, err, connect.CodeInvalidArgument)
	_, err = f.service.SaveDocument(t.Context(), request(f, &lgtmv1.SaveDocumentRequest{
		Harness: HarnessAntigravity, Text: `{"colorScheme":"dark"}`,
	}))
	if err != nil {
		t.Fatal(err)
	}
	plan := f.plan(t, p.id, HarnessAntigravity)
	// A historical level containing an ignored key produces exactly the same launch.
	historical, err := combine(level("", 0, doc(HarnessAntigravity, `{"colorScheme":"dark","theme":"light"}`, 0)))
	if err != nil {
		t.Fatal(err)
	}
	files, _ := historical.files(HarnessAntigravity)
	if !bytes.Equal(plan.filesHash, FilesHash(files)) || !bytes.Contains(files[0].Content, []byte("dark")) {
		t.Fatal("the file revision does not match the installed Antigravity owner settings")
	}
}

// A repository file that a start names waits for the owner once per content; an approved
// content goes with every later start of the repository, and a refusal withdraws it (rules 34 to
// 34e).
func TestRepositoryFileSkipsOldAgentsRequests(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_auto_import")
	p := f.addProject(t, "", HarnessClaude)
	f.saveStart(t, p, f.plan(t, p.id, HarnessClaude))
	text := "Repository rule.\n"
	sum := sha256.Sum256([]byte(text))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repository_file_approvals
(repository_id,sha256,name,decision,text,seen_at) VALUES ($1,$2,'AGENTS.md','waiting',$3,clock_timestamp())`,
			p.repository, sum[:], text)
		return err
	})
	list, err := f.service.ListRepositoryFileApprovals(t.Context(), request(f, &lgtmv1.ListRepositoryFileApprovalsRequest{RepositoryId: p.repository}))
	if err != nil || len(list.Msg.GetApprovals()) != 0 {
		t.Fatalf("An old AGENTS.md request must not surface: %v, %v", list, err)
	}
}

func TestRepositoryFileWaitsForTheOwner(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_setup_repository_file")
	p := f.addProject(t, "", HarnessClaude)
	f.saveStart(t, p, f.plan(t, p.id, HarnessClaude))
	text := "# Rules\nRun the tests.\n"
	sum := sha256.Sum256([]byte(text))
	event := &linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
		AgentId: p.agent, StartId: p.start, RunId: p.run,
		RepositoryFile: &linkv1.RepositoryFile{Name: "CLAUDE.md", Size: uint64(len(text)), Sha256: sum[:], Text: &text},
	}}}
	for range 2 {
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ObserveAgentStarted(ctx, tx, f.machine, event)
		})
	}
	repositoryID := p.repository
	list, err := f.service.ListRepositoryFileApprovals(t.Context(), request(f, &lgtmv1.ListRepositoryFileApprovalsRequest{RepositoryId: repositoryID}))
	if err != nil {
		t.Fatalf("ListRepositoryFileApprovals failed: %v", err)
	}
	approvals := list.Msg.GetApprovals()
	if len(approvals) != 1 || approvals[0].GetDecision() != lgtmv1.RepositoryFileDecision_REPOSITORY_FILE_DECISION_WAITING ||
		approvals[0].GetText() != text {
		t.Fatalf("The approvals are %v, want one waiting content.", approvals)
	}
	setup, err := f.service.GetAgentSetup(t.Context(), request(f, &lgtmv1.GetAgentSetupRequest{AgentId: p.agent}))
	if err != nil || setup.Msg.GetRepositoryFile().GetName() != "CLAUDE.md" || setup.Msg.GetRepositoryFile().GetGiven() {
		t.Fatalf("The setup shows the repository file %v, %v.", setup, err)
	}

	if _, err := f.service.ApproveRepositoryFile(t.Context(), request(f, &lgtmv1.ApproveRepositoryFileRequest{RepositoryId: repositoryID, Sha256: sum[:]})); err != nil {
		t.Fatalf("ApproveRepositoryFile failed: %v", err)
	}
	start := &linkv1.StartAgent{}
	if _, err := f.plan(t, p.id, HarnessClaude).Apply(start, roles.Instructions{}); err != nil {
		t.Fatal(err)
	}
	if len(start.GetApprovedRepositoryFiles()) != 1 || !bytes.Equal(start.GetApprovedRepositoryFiles()[0], sum[:]) {
		t.Fatalf("The start carries %x, want the approved content.", start.GetApprovedRepositoryFiles())
	}

	if _, err := f.service.RefuseRepositoryFile(t.Context(), request(f, &lgtmv1.RefuseRepositoryFileRequest{RepositoryId: repositoryID, Sha256: sum[:]})); err != nil {
		t.Fatalf("RefuseRepositoryFile failed: %v", err)
	}
	start = &linkv1.StartAgent{}
	if _, err := f.plan(t, p.id, HarnessClaude).Apply(start, roles.Instructions{}); err != nil {
		t.Fatal(err)
	}
	if len(start.GetApprovedRepositoryFiles()) != 0 {
		t.Fatal("A withdrawn content still goes with a start.")
	}
	other := sha256.Sum256([]byte("unseen"))
	_, err = f.service.ApproveRepositoryFile(t.Context(), request(f, &lgtmv1.ApproveRepositoryFileRequest{RepositoryId: repositoryID, Sha256: other[:]}))
	requireCode(t, err, connect.CodeNotFound)
}
