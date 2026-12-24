package architecture

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The notes of changed cards hold no job, no import and no coverage. These tests run the describing
// step with the fake engine, whose files in fakeEngine.changed changed through one task.

// notes calls architecture_describe with notes only, as the agent on the checkout's runner.
func (f *fixture) notes(agentID string, notes ...*linkv1.ArchitectureChangeNote) *linkv1.ArchitectureToolResult {
	f.t.Helper()
	return f.tool(agentID, f.machine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Describe{
		Describe: &linkv1.ArchitectureDescriptionBatch{Notes: notes},
	}}).GetArchitecture()
}

// noteOf writes a note of its own for a changed file.
func noteOf(path string) *linkv1.ArchitectureChangeNote {
	n := strings.TrimSuffix(strings.TrimPrefix(path, "server/part"), ".go")
	return &linkv1.ArchitectureChangeNote{Item: path, Note: "Order step " + n + " now keeps its own record, which the refund flow needed."}
}

// describingWithNotes starts an analysis with the agent on a scan of count server files, of which
// the first changed ones changed through a task and the first described ones need a description,
// with content of the mark, and waits until the agent's boundaries are accepted. It returns the job and the paths.
func (f *fixture) describingWithNotes(count, changed, described int, mark ...string) (string, []string) {
	f.t.Helper()
	scan, paths := largeScan(count)
	for _, file := range scan.GetFiles() {
		// Another mark is other content, which needs new descriptions.
		file.Hash += strings.Join(mark, "")
	}
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.described, f.engine.changed = paths[:described], paths[:changed]
	f.engine.mu.Unlock()
	job := f.startJob(true, false)
	f.planning(job.GetId())
	if result := f.submit(f.agentNow(), goodPlan()); !result.GetAccepted() {
		f.t.Fatalf("The plan was refused: %v", result)
	}
	return job.GetId(), paths
}

// agentNow is the agent of the newest conversation that the fake started.
func (f *fixture) agentNow() string {
	starts, _ := f.chats.counts()
	return fmt.Sprintf("agent-%d", starts)
}

// savedNotes counts the stored notes of a repository.
func (f *fixture) savedNotes() int {
	f.t.Helper()
	return f.count(`SELECT count(*) FROM architecture_change_notes WHERE repository_id = $1`, f.repo)
}

// missingNotes is the warning of a job that ended with fewer notes than it asked for.
func missingNotes(done, wanted int) string {
	return fmt.Sprintf(warnNotesMissing, done, wanted)
}

// TestNotesAloneAdvanceTheJob checks on SQLite and PostgreSQL that a step that sends only notes,
// while every description is done, records the notes and advances the job, that a note that another
// card carries is refused, and that the job ends when the last note arrives without asking the
// agent again.
func TestNotesAloneAdvanceTheJob(t *testing.T) {
	t.Parallel()
	onBothStores(t, notesAloneAdvanceTheJob)
}

func notesAloneAdvanceTheJob(t *testing.T, f *fixture) {
	id, paths := f.describingWithNotes(3, 2, 0)
	f.until("the job waits for the notes", func() bool { return f.job(id).describing() })
	if job := f.job(id); job.notesDone != 0 || job.notesNeeded != 2 || !strings.Contains(job.activity, "notes") {
		t.Fatalf("The job does not wait for the notes: %d of %d, %q", job.notesDone, job.notesNeeded, job.activity)
	}
	if text := f.notes(f.agentNow()).GetText(); !strings.Contains(text, "Notes: 0 changed cards carry") || !strings.Contains(text, "f:"+paths[0]) {
		t.Fatalf("The answer does not list the changed cards: %q", text)
	}
	first := noteOf(paths[0])
	if result := f.notes(f.agentNow(), first); !result.GetAccepted() {
		t.Fatalf("The note was refused: %q", result.GetText())
	}
	if job := f.job(id); job.notesDone != 1 || !job.describing() {
		t.Fatalf("One note did not advance the job: %d of %d, describing %v", job.notesDone, job.notesNeeded, job.describing())
	}
	if got := f.savedNotes(); got != 1 {
		t.Fatalf("The repository holds %d notes, want 1", got)
	}
	// The same words on the second card are refused, and so is a card that did not change.
	copied := &linkv1.ArchitectureChangeNote{Item: paths[1], Note: first.GetNote()}
	if result := f.notes(f.agentNow(), copied); result.GetAccepted() || !strings.Contains(result.GetText(), "Another card carries the same note") {
		t.Fatalf("A note of another card was accepted: %q", result.GetText())
	}
	if result := f.notes(f.agentNow(), noteOf(paths[2])); result.GetAccepted() || !strings.Contains(result.GetText(), "names no card that changed") {
		t.Fatalf("A note of an unchanged card was accepted: %q", result.GetText())
	}
	if result := f.notes(f.agentNow(), noteOf(paths[1])); !result.GetAccepted() {
		t.Fatalf("The second note was refused: %q", result.GetText())
	}
	ended := f.ended(id)
	if ended.state != jobSucceeded || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		ended.notesDone != 2 || ended.incompleteSentence != "" || slices.Contains(ended.warnings, missingNotes(1, 2)) {
		t.Fatalf("The notes did not end the job complete: %+v", jobView(ended))
	}
	// Nothing waits on the notes again: the agent was never asked, and a late end of a turn sends nothing.
	f.turnEnds(f.agentNow(), f.machine)
	if _, sends := f.chats.counts(); sends != 0 {
		t.Fatalf("The agent was asked %d times after it sent every note.", sends)
	}
	if got := f.savedNotes(); got != 2 {
		t.Fatalf("The repository holds %d notes, want 2", got)
	}
}

// TestAnAgentWithoutNotesEndsAfterBoundedRounds checks on SQLite and PostgreSQL that an agent that
// never sends notes, such as one whose tool has no field for them, holds the job for at most
// maxNoteRounds messages, that the job then ends complete with the missing notes reported apart,
// and that an agent that sends a note each round is still asked at most maxNoteRounds times.
func TestAnAgentWithoutNotesEndsAfterBoundedRounds(t *testing.T) {
	t.Parallel()
	onBothStores(t, agentWithoutNotesEndsAfterBoundedRounds)
}

func agentWithoutNotesEndsAfterBoundedRounds(t *testing.T, f *fixture) {
	id, _ := f.describingWithNotes(3, 2, 0)
	f.until("the job waits for the notes", func() bool { return f.job(id).describing() })
	f.turnEnds(f.agentNow(), f.machine)
	f.until("the agent is asked for the notes", func() bool { _, sends := f.chats.counts(); return sends == 1 })
	if text := f.chats.lastSend().text; !strings.Contains(text, "0 changed cards carry a note") || !strings.Contains(text, "usually 3 to 15 and at least 2") {
		t.Fatalf("The message does not ask for the notes: %q", text)
	}
	f.until("the round is recorded", func() bool { return f.job(id).turnsEnded == 0 })
	f.turnEnds(f.agentNow(), f.machine)
	ended := f.ended(id)
	if _, sends := f.chats.counts(); sends != 1 {
		t.Fatalf("An agent without notes was asked %d times.", sends)
	}
	if ended.state != jobSucceeded || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		ended.incompleteSentence != "" || !slices.Contains(ended.warnings, missingNotes(0, 2)) {
		t.Fatalf("The job without notes did not end complete with the notes reported apart: %+v %v", jobView(ended), ended.warnings)
	}
	if got := f.savedNotes(); got != 0 {
		t.Fatalf("The repository holds %d notes, want none", got)
	}

	// An agent that sends one note each round is asked at most maxNoteRounds times.
	id, paths := f.describingWithNotes(5, 4, 0)
	f.until("the second job waits for the notes", func() bool { return f.job(id).describing() })
	_, base := f.chats.counts()
	for round := range maxNoteRounds + 1 {
		f.turnEnds(f.agentNow(), f.machine)
		if round == maxNoteRounds {
			break
		}
		f.until("the agent is asked again", func() bool { _, sends := f.chats.counts(); return sends == base+round+1 })
		f.until("the round is recorded", func() bool { return f.job(id).turnsEnded == 0 })
		if result := f.notes(f.agentNow(), noteOf(paths[round])); !result.GetAccepted() {
			t.Fatalf("The note of round %d was refused: %q", round, result.GetText())
		}
	}
	ended = f.ended(id)
	if _, sends := f.chats.counts(); sends-base != maxNoteRounds {
		t.Fatalf("The agent was asked %d times, want %d.", sends-base, maxNoteRounds)
	}
	if ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || ended.notesDone != maxNoteRounds ||
		!slices.Contains(ended.warnings, missingNotes(maxNoteRounds, graph.MinChangeNotes)) {
		t.Fatalf("The bounded job ended as %+v %v", jobView(ended), ended.warnings)
	}
}

// TestNotesNeverChangeTheCoverage checks on SQLite and PostgreSQL that a map whose descriptions
// cover the code is complete, reviewed and maps an import although notes are missing, and that a
// map with missing descriptions stays partial although every note is present.
func TestNotesNeverChangeTheCoverage(t *testing.T) {
	t.Parallel()
	onBothStores(t, notesNeverChangeTheCoverage)
}

func notesNeverChangeTheCoverage(t *testing.T, f *fixture) {
	judged := func(id string) (string, bool) {
		t.Helper()
		job := f.job(id)
		var state string
		var reusable bool
		f.write(func(ctx context.Context, tx *store.Tx) error {
			g, err := readGraph(ctx, tx, job.graphID)
			if err != nil {
				return err
			}
			reusable = reusableImportGraph(g, "rev1")
			state, _, err = importJobOutcome(ctx, tx, id, "rev1")
			return err
		})
		return state, reusable
	}

	// Every description, no note.
	id, paths := f.describingWithNotes(3, 1, 3)
	f.until("the job describes", func() bool { return f.job(id).describing() })
	if result := f.describe(f.agentNow(), batch(paths)...).GetArchitecture(); !result.GetAccepted() {
		t.Fatalf("The descriptions were refused: %q", result.GetText())
	}
	f.turnEnds(f.agentNow(), f.machine)
	f.until("the agent is asked for the notes", func() bool { _, sends := f.chats.counts(); return sends == 1 })
	f.until("the round is recorded", func() bool { return f.job(id).turnsEnded == 0 })
	f.turnEnds(f.agentNow(), f.machine)
	ended := f.ended(id)
	if ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || ended.incompleteSentence != "" ||
		ended.descriptionsDone != 3 || ended.descriptionsNeeded != 3 || !slices.Contains(ended.warnings, missingNotes(0, 1)) {
		t.Fatalf("A described map without notes is not complete: %+v %v", jobView(ended), ended.warnings)
	}
	if info := f.state(f.repo).GetGraph(); info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		!info.GetAgentReviewed() || info.GetIncompleteSentence() != "" {
		t.Fatalf("The saved graph is not a complete reviewed map: %v", info)
	}
	if state, reusable := judged(id); state != "mapped" || !reusable {
		t.Fatalf("A described map without notes was judged %s, reusable %v.", state, reusable)
	}

	// Every note, one description of three.
	id, paths = f.describingWithNotes(3, 1, 3, "second")
	f.until("the second job describes", func() bool { return f.job(id).describing() })
	_, base := f.chats.counts()
	if result := f.notes(f.agentNow(), noteOf(paths[0])); !result.GetAccepted() {
		t.Fatalf("The note was refused: %q", result.GetText())
	}
	if result := f.describe(f.agentNow(), batch(paths[:1])...).GetArchitecture(); !result.GetAccepted() {
		t.Fatalf("The description was refused: %q", result.GetText())
	}
	for round := range describeStalls + 1 {
		f.turnEnds(f.agentNow(), f.machine)
		if round == describeStalls {
			break
		}
		f.until("the agent is asked to continue", func() bool { _, sends := f.chats.counts(); return sends == base+round+1 })
		f.until("the round is recorded", func() bool { return f.job(id).turnsEnded == 0 })
	}
	ended = f.ended(id)
	if ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || !strings.Contains(ended.incompleteSentence, "2 of 3") ||
		ended.notesDone != 1 || ended.notesNeeded != 1 {
		t.Fatalf("A map with every note and missing descriptions is not partial: %+v", jobView(ended))
	}
	if state, reusable := judged(id); state != "partial" || reusable {
		t.Fatalf("A map with missing descriptions was judged %s, reusable %v.", state, reusable)
	}
}

// stubImportModels stands in for the import's choice of models. The tests here never ask it.
type stubImportModels struct{}

func (stubImportModels) ImportArchitecture(context.Context, *store.Tx, string, string) (*lgtmv1.ModelResolution, error) {
	return nil, nil
}

// TestAnImportNeverWaitsForNotes checks on SQLite and PostgreSQL that the analysis of an import
// ends as soon as its descriptions are complete, although changed cards have no note, and that the
// import counts the map as mapped.
func TestAnImportNeverWaitsForNotes(t *testing.T) {
	t.Parallel()
	onBothStores(t, importNeverWaitsForNotes)
}

func importNeverWaitsForNotes(t *testing.T, f *fixture) {
	f.stop()
	f.importModels = stubImportModels{}
	f.restart()
	scan, paths := largeScan(3)
	f.hub.set(func(h *fakeHub) { h.next = scan })
	f.engine.mu.Lock()
	f.engine.changed = paths[:2]
	f.engine.mu.Unlock()
	job := f.startJob(true, false)
	f.planning(job.GetId())
	// The job belongs to the import of a project that starts at the scanned commit.
	project := newID(t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal) VALUES ($1, $2, $3, $4, $5, 'Project', 'goal')`,
			project, f.repo, f.folder, f.machine, newID(t)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_start_commit = 'rev1' WHERE id = $1`, project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO import_discovery (project_id, part, state, job_id) VALUES ($1, 'architecture', 'working', $2)`,
			project, job.GetId())
		return err
	})
	if result := f.submit(f.agentNow(), goodPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result)
	}
	ended := f.ended(job.GetId())
	if ended.state != jobSucceeded || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		ended.describingStartedAt != nil || !slices.Contains(ended.warnings, missingNotes(0, 2)) {
		t.Fatalf("The import's analysis waited for the notes: %+v %v", jobView(ended), ended.warnings)
	}
	if _, sends := f.chats.counts(); sends != 0 {
		t.Fatalf("The import's agent was asked %d times for notes.", sends)
	}
	var state string
	f.write(func(ctx context.Context, tx *store.Tx) error {
		var err error
		state, _, err = importJobOutcome(ctx, tx, job.GetId(), "rev1")
		return err
	})
	if state != "mapped" {
		t.Fatalf("The import without notes was judged %s.", state)
	}
}
