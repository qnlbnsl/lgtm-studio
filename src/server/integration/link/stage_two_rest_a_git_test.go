package linktest

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A3 builds the fixture executables, starts a lead and prepares two full pages of Git history.
func TestStageTwoRestA3GitReads(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	for _, file := range []string{"staged.txt", "unstaged.txt", "old-name.txt", "large.txt", "history.txt"} {
		restAWrite(t, f.checkout, file, []byte("original\n"))
	}
	sprintNineCommit(t, f.checkout, "Prepare Git status files")
	for i := 1; i <= 60; i++ {
		sprintSevenGit(t, f.checkout, "commit", "--allow-empty", "-m", fmt.Sprintf("History %02d", i))
	}

	lead, project, path := f.lead(t, "Inspect Git.")
	ref := restAAgent(lead)
	target := s1RepoWriteCommit(t, f.checkout, "base.txt", "The merge target advanced.\n")
	first := s1RepoWriteCommit(t, path, "first.txt", "The lead's first commit.\n")
	head := s1RepoWriteCommit(t, path, "history.txt", "The lead's most recent commit.\n")
	restAWrite(t, path, "staged.txt", []byte("staged first\nstaged second\n"))
	restAWrite(t, path, "unstaged.txt", []byte("unstaged only\n"))
	const line = "This line is large.\n"
	restAWrite(t, path, "large.txt", []byte(strings.Repeat(line, (3<<20)/len(line)+1)))
	sprintSevenGit(t, path, "add", "staged.txt")
	sprintSevenGit(t, path, "mv", "old-name.txt", "new-name.txt")

	checkouts := f.checkouts(t, &webv1.ListCheckoutsRequest{ProjectId: project})
	agentCheckout := restACheckoutForAgent(checkouts, lead)
	branch := sprintSevenGit(t, path, "branch", "--show-current")
	status := f.status(t, ref)
	if status.GetBranch() != branch || status.GetHead() != head || status.GetAhead() != 2 || status.GetBehind() != 1 ||
		agentCheckout.GetAgentId() != lead || agentCheckout.GetRunnerId() != f.id ||
		agentCheckout.GetRunnerName() != "Files and Git machine" || agentCheckout.GetBranch() != branch {
		t.Errorf("Got status %v and checkout %v, want the lead's branch on its machine at %s, two ahead and one behind %s.",
			status, agentCheckout, head, target)
	}
	changes := make(map[string]*webv1.GitChange)
	for _, change := range status.GetChanges() {
		changes[change.GetPath()] = change
	}
	staged, unstaged, renamed := changes["staged.txt"], changes["unstaged.txt"], changes["new-name.txt"]
	if staged.GetIndex() != "M" || staged.GetWorktree() != " " || staged.GetAdded() != 2 || staged.GetDeleted() != 1 ||
		unstaged.GetIndex() != " " || unstaged.GetWorktree() != "M" || unstaged.GetAdded() != 1 || unstaged.GetDeleted() != 1 ||
		renamed.GetIndex() != "R" || renamed.GetOldPath() != "old-name.txt" {
		t.Errorf("Status did not distinguish the two modifications and the rename: %v.", status.GetChanges())
	}
	diff := f.diff(t, ref, "staged.txt", webv1.DiffSide_DIFF_SIDE_STAGED, nil)
	if diff.GetLarge() || diff.GetBinary() || !strings.Contains(diff.GetPatch(), "-original\n+staged first\n+staged second") {
		t.Errorf("The staged diff did not return the changed lines of the patch: %v.", diff)
	}
	large := f.diff(t, ref, "large.txt", webv1.DiffSide_DIFF_SIDE_UNSTAGED, nil)
	if !large.GetLarge() || large.GetBinary() || large.GetPatch() != "" {
		t.Errorf("The 3 MiB text diff returned large=%t, binary=%t and %d bytes of patch.", large.GetLarge(), large.GetBinary(), len(large.GetPatch()))
	}

	log := restARPC(t, "read the newest Git history page", f.git.ListCommits, &webv1.ListCommitsRequest{Checkout: ref, Limit: 30})
	commits := log.GetCommits()
	if len(commits) != 30 || !log.GetMore() {
		t.Errorf("The first history page has %d commits and more=%t, want 30 and more.", len(commits), log.GetMore())
	}
	if len(commits) >= 2 {
		newest := commits[0]
		if newest.GetHash() != head || commits[1].GetHash() != first || newest.GetAuthorName() != "Fixture" ||
			newest.GetAuthorTime() == nil || !slices.Contains(newest.GetRefs(), branch) || !slices.Equal(newest.GetParents(), []string{first}) {
			t.Errorf("The first commit did not contain its hash, author, time, branch and parent: %v.", newest)
		}
		after := commits[len(commits)-1].GetHash()
		second := restARPC(t, "read the next Git history page", f.git.ListCommits,
			&webv1.ListCommitsRequest{Checkout: ref, After: &after, Limit: 30}).GetCommits()
		if len(second) != 30 || len(second) > 0 && !slices.Contains(commits[len(commits)-1].GetParents(), second[0].GetHash()) {
			t.Errorf("The next history page has %d commits or starts at the wrong commit.", len(second))
		}
	}
	detail := restARPC(t, "open one commit", f.git.GetCommit, &webv1.GetCommitRequest{Checkout: ref, Commit: head})
	files := detail.GetFiles()
	if detail.GetCommit().GetHash() != head || detail.GetCommit().GetSubject() != "The lead's work on history.txt" ||
		len(files) != 1 || files[0].GetPath() != "history.txt" || files[0].GetAdded() != 1 || files[0].GetDeleted() != 1 {
		t.Errorf("The commit detail did not return the commit and its one changed file: %v.", detail)
	}
	commitDiff := f.diff(t, ref, "history.txt", webv1.DiffSide_DIFF_SIDE_COMMIT, &head)
	if !strings.Contains(commitDiff.GetPatch(), "-original\n+The lead's most recent commit.") {
		t.Errorf("The commit diff did not show its changed line: %v.", commitDiff)
	}
}

func restACheckoutForAgent(checkouts []*webv1.Checkout, agentID string) *webv1.Checkout {
	for _, checkout := range checkouts {
		if checkout.GetAgentId() == agentID {
			return checkout
		}
	}
	return nil
}

func (f *restAFixture) status(t *testing.T, ref *webv1.CheckoutRef) *webv1.GitStatus {
	t.Helper()
	return restARPC(t, "read Git status", f.git.GetGitStatus, &webv1.GetGitStatusRequest{Checkout: ref}).GetStatus()
}

func (f *restAFixture) diff(t *testing.T, ref *webv1.CheckoutRef, path string, side webv1.DiffSide, commit *string) *webv1.GetGitDiffResponse {
	t.Helper()
	return restARPC(t, "read the diff of "+path, f.git.GetGitDiff,
		&webv1.GetGitDiffRequest{Checkout: ref, Path: path, Side: side, Commit: commit, Context: 3})
}

// A4 builds the real runner helper and stand-in before starting a project lead.
func TestStageTwoRestA4GitChanges(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	const first, second, untracked = "first.txt", "second.txt", "untracked.txt"
	for _, name := range []string{first, second} {
		restAWrite(t, f.checkout, name, []byte("original\n"))
	}
	sprintNineCommit(t, f.checkout, "Prepare tracked files")
	lead, _, path := f.lead(t, "Change Git.")
	ref := restAAgent(lead)

	for _, name := range []string{first, second, untracked} {
		restAWrite(t, path, name, []byte("changed\n"))
	}
	stage := func(paths []string, all, unstage bool) {
		restAChange(t, "change the index", f.git.StageFiles, &webv1.StageFilesRequest{
			Checkout: ref, Paths: paths, All: all, Unstage: unstage,
		})
	}
	requireIndex := func(want string) {
		t.Helper()
		if got := sprintSevenGit(t, path, "diff", "--cached", "--name-only"); got != want {
			t.Errorf("Index contains %q, want %q.", got, want)
		}
	}
	stage([]string{first}, false, false)
	requireIndex(first)
	stage([]string{first}, false, true)
	requireIndex("")
	stage(nil, true, false)
	requireIndex(first + "\n" + second + "\n" + untracked)
	stage(nil, true, true)
	requireIndex("")

	stage([]string{first}, false, false)
	restAWrite(t, path, first, []byte("changed again\n"))
	restAChange(t, "discard one file's unstaged changes", f.git.DiscardChanges,
		&webv1.DiscardChangesRequest{Checkout: ref, Paths: []string{first}})
	if sprintNineRead(t, filepath.Join(path, first)) != "changed\n" ||
		sprintNineRead(t, filepath.Join(path, second)) != "changed\n" {
		t.Error("Discard of one file did not restore just that file from the index.")
	}
	restAWrite(t, path, first, []byte("another unstaged change\n"))
	restAChange(t, "discard all tracked unstaged changes", f.git.DiscardChanges, &webv1.DiscardChangesRequest{Checkout: ref, All: true})
	if sprintNineRead(t, filepath.Join(path, first)) != "changed\n" ||
		sprintNineRead(t, filepath.Join(path, second)) != "original\n" ||
		sprintNineRead(t, filepath.Join(path, untracked)) != "changed\n" {
		t.Error("Discard all did not restore both tracked files from the index and keep the untracked file.")
	}
	requireIndex(first)

	// This hook would leave a marker and reject the commit if it ran.
	hook := filepath.Join(f.checkout, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nprintf ran > hook-ran\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	before := sprintSevenGit(t, path, "rev-parse", "HEAD")
	const message = "Commit the staged file"
	request := s1RepoKeyed(&webv1.CommitChangesRequest{Checkout: ref, Message: message})
	reply, err := f.git.CommitChanges(t.Context(), request)
	firstCommit := restAResult(t, "commit while a rejecting hook is installed", reply, err).GetCommit()
	again := connect.NewRequest(request.Msg)
	again.Header().Set("Lgtm-Request-Key", request.Header().Get("Lgtm-Request-Key"))
	reply, err = f.git.CommitChanges(t.Context(), again)
	replayed := restAResult(t, "replay the same commit request key", reply, err).GetCommit()
	if firstCommit == "" || replayed != firstCommit ||
		sprintSevenGit(t, path, "rev-parse", "HEAD") != firstCommit ||
		sprintSevenGit(t, path, "rev-parse", "HEAD^") != before ||
		sprintSevenGit(t, path, "log", "-1", "--format=%s") != message {
		t.Error("The repeated request key did not return the same single commit.")
	}
	if !sprintNineMissing(filepath.Join(path, "hook-ran")) {
		t.Error("The commit ran the repository's pre-commit hook.")
	}
}

// A5 starts a project lead and a team lead before exercising integration and two conflicted merges.
func TestStageTwoRestA5MergesAndConflicts(t *testing.T) {
	t.Parallel()
	f := newRestAFixture(t, true)
	const conflictFile, abortFile = "conflict.txt", "abort.txt"
	conflictText := func(first, second string) string {
		return "header\n" + first + "\n" + strings.Repeat("shared line\n", 12) + second + "\nfooter\n"
	}
	restAWrite(t, f.checkout, conflictFile, []byte(conflictText("base first", "base second")))
	restAWrite(t, f.checkout, abortFile, []byte("common\n"))
	sprintNineCommit(t, f.checkout, "Prepare two files for conflicted updates")
	f.setPlan(func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenWait(partThreeAAgreed),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Team integration", "goal": "Make a change for integration.",
				}}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "team-started", ArgumentsFile: "start-team"}),
				sevenText("The team lead has started."),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				sevenMark("working"), sevenWait("finish"), sevenText("The team change is ready."),
			}}
		}
		return config
	})
	lead, leadStart, project := f.createLead(t, "Integrate and update Git.")
	f.work.agree(t, project, leadStart)
	sprint := partThreeAText(f.work.succeeded(t, leadStart, "plan"), "sprint_id")
	f.writeArguments(t, leadStart, "start-team", map[string]any{
		"role": "team_lead", "sprint_id": sprint, "work_area": "backend", "task": "Prepare a team change.",
	})
	teamLead := partThreeAText(f.work.succeeded(t, leadStart, "team-started"), "worker_id")
	teamStart, _ := f.startAgentOf(t, teamLead)
	f.waitMarker(t, teamStart, "working")
	path := f.idle(t, lead).GetWorktreePath()
	ref := restAAgent(lead)
	var teamID, teamBranch string
	for _, team := range f.work.teams(t, project) {
		if team.GetLeadAgentId() == teamLead {
			teamID, teamBranch = team.GetId(), team.GetBranch()
		}
	}
	if teamID == "" {
		t.Fatal("The team lead has no team.")
	}

	baseHead := s1RepoWriteCommit(t, f.checkout, "base.txt", "The first upstream change.\n")
	updated := f.update(t, ref)
	afterUpdate := sprintSevenGit(t, path, "rev-parse", "HEAD")
	if updated.GetOutcome() != webv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED ||
		updated.GetCommit() != afterUpdate || sprintSevenGit(t, path, "merge-base", afterUpdate, baseHead) != baseHead {
		t.Errorf("Update from base returned %v and left HEAD at %s, want a commit containing %s.", updated, afterUpdate, baseHead)
	}

	check := &webv1.CheckIntegrationRequest{TeamId: teamID}
	blockers := restARPC(t, "check integration while a team lead works", f.git.CheckIntegration, check).GetBlockers()
	if !slices.Contains(blockers, "An agent of the team is working.") {
		t.Errorf("Integration blockers = %v, want the working team lead.", blockers)
	}
	integrate := &webv1.IntegrateTeamRequest{TeamId: teamID}
	_, err := f.git.IntegrateTeam(t.Context(), s1RepoKeyed(integrate))
	restARequireError(t, err, connect.CodeFailedPrecondition, "The team cannot be integrated yet.")
	teamPath := f.log.latest(teamLead).GetWorktreePath()
	if teamPath == "" {
		t.Fatal("The team lead has no worktree.")
	}
	teamHead := s1RepoWriteCommit(t, teamPath, "team.txt", "The team lead's change.\n")
	f.release(t, teamStart, "finish")
	f.idle(t, teamLead)
	// The team lead's end wakes the project lead, whose turn blocks integration until it ends.
	waitFor(t, sprintSixWait, "integration to be unblocked after the team lead is idle", func() bool {
		blockers = restARPC(t, "check integration after the team lead is idle", f.git.CheckIntegration, check).GetBlockers()
		return len(blockers) == 0
	})
	f.idle(t, lead)
	// The agent watch can still show the preceding idle state when the thread
	// already shows the notice. Wait for an idle state that includes that notice.
	waitForMergeTurn := func(text string) {
		t.Helper()
		var revision uint64
		f.waitThread(t, lead, "the lead's merge notice", func(items []*webv1.ThreadItem) bool {
			for _, item := range items {
				if strings.Contains(item.GetText(), text) {
					revision = item.GetThreadRevision()
					return true
				}
			}
			return false
		})
		f.log.wait(t, sprintSixWait, "the lead to finish the merge notice turn", lead, func(agent *webv1.Agent) bool {
			return sprintFiveIdle(agent) && agent.ActiveTurn == nil && agent.GetThreadRevision() >= revision
		})
	}
	integrated := restAChange(t, "integrate the team's branch", f.git.IntegrateTeam, integrate).GetResult()
	parents := strings.Fields(sprintSevenGit(t, path, "show", "-s", "--format=%P", "HEAD"))
	if integrated.GetOutcome() != webv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED ||
		!slices.Equal(parents, []string{afterUpdate, teamHead}) ||
		sprintNineRead(t, filepath.Join(path, "team.txt")) != "The team lead's change.\n" {
		t.Errorf("Integration returned %v and parents %v, want a two-parent merge with the team's change.", integrated, parents)
	}
	waitForMergeTurn("The owner merged " + teamBranch + " into your branch.")

	ours := s1RepoWriteCommit(t, path, conflictFile, conflictText("our first", "our second"))
	theirs := s1RepoWriteCommit(t, f.checkout, conflictFile, conflictText("their first", "their second"))
	conflicted := f.update(t, ref)
	if conflicted.GetOutcome() != webv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS ||
		!slices.Equal(conflicted.GetConflicted(), []string{conflictFile}) {
		t.Errorf("The update returned %v, want an open conflict in %s.", conflicted, conflictFile)
	}
	view := restARPC(t, "open the conflicted file", f.git.GetConflict, &webv1.GetConflictRequest{Checkout: ref, Path: conflictFile})
	var blocks []*webv1.ConflictBlock
	var agreed []string
	for _, part := range view.GetParts() {
		if block := part.GetBlock(); block != nil {
			blocks = append(blocks, block)
		}
		agreed = append(agreed, part.GetAgreed().GetLines()...)
	}
	if view.GetTooLarge() || len(view.GetFingerprint()) != 32 || len(blocks) != 2 ||
		!slices.Equal(blocks[0].GetOurs(), []string{"our first"}) ||
		!slices.Equal(blocks[0].GetBase(), []string{"base first"}) ||
		!slices.Equal(blocks[0].GetTheirs(), []string{"their first"}) ||
		!slices.Equal(blocks[1].GetOurs(), []string{"our second"}) ||
		!slices.Equal(blocks[1].GetBase(), []string{"base second"}) ||
		!slices.Equal(blocks[1].GetTheirs(), []string{"their second"}) ||
		!slices.Contains(agreed, "header") || !slices.Contains(agreed, "footer") {
		t.Errorf("The conflict did not return two three-sided blocks with their agreed lines and fingerprint: %v.", view)
	}
	restAChange(t, "resolve each block and stage the file", f.git.ResolveConflict, &webv1.ResolveConflictRequest{
		Checkout: ref, Path: conflictFile, Fingerprint: view.GetFingerprint(),
		Choices: []webv1.ConflictChoice{webv1.ConflictChoice_CONFLICT_CHOICE_OURS, webv1.ConflictChoice_CONFLICT_CHOICE_THEIRS},
	})
	want := conflictText("our first", "their second")
	if sprintNineRead(t, filepath.Join(path, conflictFile)) != want ||
		sprintSevenGit(t, path, "show", ":"+conflictFile) != strings.TrimSuffix(want, "\n") ||
		sprintSevenGit(t, path, "diff", "--name-only", "--diff-filter=U") != "" {
		t.Error("The chosen result was not written and staged.")
	}
	finished := restAChange(t, "continue the merge", f.git.FinishMerge, &webv1.FinishMergeRequest{Checkout: ref})
	parents = strings.Fields(sprintSevenGit(t, path, "show", "-s", "--format=%P", "HEAD"))
	if finished.GetCommit() == "" || !slices.Equal(parents, []string{ours, theirs}) || f.status(t, ref).GetMerge() != nil {
		t.Errorf("Continue returned %v and parents %v, want a completed two-parent merge.", finished, parents)
	}
	waitForMergeTurn("The owner finished the merge in your worktree with commit ")

	s1RepoWriteCommit(t, f.checkout, abortFile, "base's later change\n")
	s1RepoWriteCommit(t, path, abortFile, "lead's later change\n")
	beforeAbort := s1RepoCheckout(t, path)
	if result := f.update(t, ref); result.GetOutcome() != webv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS ||
		!slices.Equal(result.GetConflicted(), []string{abortFile}) {
		t.Errorf("The second update returned %v, want a conflict in %s.", result, abortFile)
	}
	restAChange(t, "abort the second merge", f.git.FinishMerge, &webv1.FinishMergeRequest{Checkout: ref, Abort: true})
	if after := s1RepoCheckout(t, path); after != beforeAbort ||
		sprintNineRead(t, filepath.Join(path, abortFile)) != "lead's later change\n" || f.status(t, ref).GetMerge() != nil {
		t.Errorf("Abort left %v, want the original worktree %v and no merge.", after, beforeAbort)
	}
}

func (f *restAFixture) update(t *testing.T, checkout *webv1.CheckoutRef) *webv1.GitMergeResult {
	t.Helper()
	return restAChange(t, "update the worktree from its merge target", f.git.UpdateFromBase,
		&webv1.UpdateFromBaseRequest{Checkout: checkout}).GetResult()
}
