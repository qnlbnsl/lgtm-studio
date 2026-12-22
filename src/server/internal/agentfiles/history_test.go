package agentfiles

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Each save is a revision of its level; the history lists them newest first with the parts they
// changed, an older revision reads as it was, and a restore saves it as the next revision (rules
// 38a to 38d).
func TestHistoryListsReadsAndRestores(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_history")
	p := f.addProject(t, "", HarnessClaude)
	repository := LevelRef{RepositoryID: p.repository}
	repositoryID := p.repository

	f.saveText(t, repository, 0, "One.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	f.saveText(t, repository, 1, "Two.", lgtmv1.LevelMode_LEVEL_MODE_ADD)
	if _, err := f.service.SaveSkill(t.Context(), request(f, &lgtmv1.SaveSkillRequest{RepositoryId: &repositoryID, BaseRevision: 2,
		Name: "review", Text: "---\nname: review\ndescription: Reviews a change.\n---\nRead the diff.\n"})); err != nil {
		t.Fatalf("SaveSkill failed: %v", err)
	}

	history, err := f.service.ListLevelHistory(t.Context(), request(f, &lgtmv1.ListLevelHistoryRequest{RepositoryId: &repositoryID}))
	if err != nil {
		t.Fatalf("ListLevelHistory failed: %v", err)
	}
	revisions := history.Msg.GetRevisions()
	if len(revisions) != 3 || revisions[0].GetRevision() != 3 || revisions[2].GetRevision() != 1 {
		t.Fatalf("The history is %v, want revisions 3, 2 and 1.", revisions)
	}
	if !slices.Contains(revisions[0].GetChanged(), "skill:review") || !slices.Contains(revisions[1].GetChanged(), "text") {
		t.Fatalf("The changed parts are %v and %v.", revisions[0].GetChanged(), revisions[1].GetChanged())
	}

	old, err := f.service.GetLevelRevision(t.Context(), request(f, &lgtmv1.GetLevelRevisionRequest{RepositoryId: &repositoryID, Revision: 1}))
	if err != nil {
		t.Fatalf("GetLevelRevision failed: %v", err)
	}
	if old.Msg.GetLevel().GetText() != "One." || len(old.Msg.GetLevel().GetSkills()) != 0 {
		t.Fatalf("Revision 1 is %v.", old.Msg.GetLevel())
	}
	_, err = f.service.GetLevelRevision(t.Context(), request(f, &lgtmv1.GetLevelRevisionRequest{RepositoryId: &repositoryID, Revision: 9}))
	requireCode(t, err, connect.CodeNotFound)

	// A restore names the revision it read, like any save.
	_, err = f.service.RestoreLevelRevision(t.Context(), request(f, &lgtmv1.RestoreLevelRevisionRequest{RepositoryId: &repositoryID, BaseRevision: 1, Revision: 1}))
	requireCode(t, err, connect.CodeAborted)
	restored, err := f.service.RestoreLevelRevision(t.Context(), request(f, &lgtmv1.RestoreLevelRevisionRequest{RepositoryId: &repositoryID, BaseRevision: 3, Revision: 1}))
	if err != nil {
		t.Fatalf("RestoreLevelRevision failed: %v", err)
	}
	level := restored.Msg.GetLevel()
	if level.GetRevision() != 4 || level.GetText() != "One." || len(level.GetSkills()) != 0 {
		t.Fatalf("The restored level is %v, want revision 4 as revision 1 was.", level)
	}
	if got := f.plan(t, p.id, HarnessClaude).guardrail; got != "One." {
		t.Fatalf("The restored guardrail text is %q.", got)
	}
}

// The global level before any save is the level that LGTM Studio ships, at revision 0, which has
// no entry in the history.
func TestGlobalLevelStartsAsShipped(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "agentfiles_history_shipped")
	reply, err := f.service.GetLevelRevision(t.Context(), request(f, &lgtmv1.GetLevelRevisionRequest{}))
	requireCode(t, err, connect.CodeNotFound)
	if reply != nil {
		t.Fatal("Revision 0 has a reply.")
	}
	history, err := f.service.ListLevelHistory(t.Context(), request(f, &lgtmv1.ListLevelHistoryRequest{}))
	if err != nil || len(history.Msg.GetRevisions()) != 0 {
		t.Fatalf("The new global level's history is %v, %v.", history, err)
	}
	plan := f.plan(t, "", HarnessAntigravity)
	if len(plan.files) == 0 {
		t.Fatal("The shipped global level gives Antigravity no settings.")
	}
}
