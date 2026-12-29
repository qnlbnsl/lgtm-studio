package agents

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestStage1WorktreeStartPoint checks item s1-repo-C1's start point: a new branch starts from
// the head of the local branch that worktree_start_point names, or from a commit named in full.
// A start point that names nothing in the checkout, or is no local branch and no full commit,
// refuses the start. A branch that exists ignores the start point.
func TestStage1WorktreeStartPoint(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	// The merge target is behind the lead's checkout, so a branch made from the checkout's commit
	// is told apart from one made from the target.
	f.run(t, f.lead, "branch", "target", f.first)
	from := func(agent, branch, point string) (string, linkv1.AgentReportReason) {
		t.Helper()
		request := f.request(branch)
		request.AgentId, request.WorktreeStartPoint = agent, &point
		checkout, reason := openWorktree(t.Context(), f.workspace, agent, request)
		if checkout == nil {
			return "", reason
		}
		_ = checkout.Dir.Close()
		return checkout.Path, reason
	}

	path, reason := from("lead-1", "lgtm/first-project-aaaaaa", "target")
	if path == "" {
		t.Fatalf("a new branch from the merge target was refused, reason %d", reason)
	}
	if got := f.run(t, path, "rev-parse", "HEAD"); got != f.first {
		t.Fatal("the new branch must start at the head of the merge target, not at the checkout's commit")
	}
	if got := f.run(t, path, "symbolic-ref", "--short", "HEAD"); got != "lgtm/first-project-aaaaaa" {
		t.Fatal("the worktree must hold the new branch")
	}
	if f.run(t, f.lead, "symbolic-ref", "--short", "HEAD") != "main" || f.run(t, f.lead, "rev-parse", "HEAD") != f.head {
		t.Fatal("the lead's checkout must keep its branch and its commit")
	}
	if f.run(t, f.lead, "rev-parse", "refs/heads/target") != f.first {
		t.Fatal("the merge target must not move")
	}

	path, reason = from("lead-2", "lgtm/second-project-bbbbbb", f.first)
	if path == "" || f.run(t, path, "rev-parse", "HEAD") != f.first {
		t.Fatalf("a new branch from a commit named in full must start there, reason %d", reason)
	}

	f.run(t, f.lead, "branch", "lgtm/existing-cccccc", f.head)
	path, reason = from("lead-3", "lgtm/existing-cccccc", "target")
	if path == "" || f.run(t, path, "rev-parse", "HEAD") != f.head {
		t.Fatalf("a branch that exists must be checked out where it is, reason %d", reason)
	}

	// Names that Git would read as something other than a local branch or a full commit.
	f.run(t, f.lead, "update-ref", "refs/remotes/origin/target", f.first)
	f.run(t, f.lead, "update-ref", "refs/tags/release", f.first)
	for i, point := range []string{
		"missing", "origin/target", "release", "HEAD", "HEAD~1", "target~1", "target^{commit}",
		f.first[:12], strings.ToUpper(f.first), "-target", "", strings.Repeat("a", 256),
	} {
		agent := "refused-" + string(rune('a'+i))
		if path, reason := from(agent, "lgtm/refused-dddddd", point); path != "" || reason != worktreeRefused {
			t.Fatalf("the start point %q must refuse the start with worktree refused, reason %d", point, reason)
		}
		requireFolder(t, filepath.Join(f.workspace, worktreesFolder, agent), false)
	}
	if out := f.run(t, f.lead, "branch", "--list", "lgtm/refused-dddddd"); out != "" {
		t.Fatal("a refused start must not leave its branch")
	}
}

// TestStage1WorktreeClaimedByAnotherStart checks item s1-repo-C1's rule that the runner never
// removes a worktree that another start still claims: a worker that shares its lead's worktree
// keeps it at the end of the lead's start, and the worktree goes once no other start claims it.
func TestStage1WorktreeClaimedByAnotherStart(t *testing.T) {
	t.Parallel()
	const accepted = linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
	f := newWorktreeFixture(t)
	path := f.worktreeOf(t, "lead", "lgtm/project-eeeeee")
	open := func() *os.File { return openClaimTestDirectory(t, path) }
	var mu sync.Mutex
	var claims checkoutClaims
	if claims.claimFor("lead-start", "lead", "", path, open()) != accepted ||
		claims.claimFor("worker-start", "worker-1", "lead", path, open()) != accepted {
		t.Fatal("the lead and a worker in its checkout must claim the lead's worktree")
	}

	if releaseWorktree(&mu, &claims, nil, f.workspace, "lead", "lead-start", path, runnerStop) {
		t.Fatal("the end of the lead's start must keep the worktree that its worker still claims")
	}
	requireFolder(t, path, true)
	if len(claims.removing) != 0 {
		t.Fatal("a removal that did not run must leave no mark on the claims")
	}
	if _, err := claims.commitRelease("worker-start", func() (uint64, error) { return 1, nil }); err != nil {
		t.Fatal("number the release of the worker's start")
	}
	if !releaseWorktree(&mu, &claims, nil, f.workspace, "lead", "lead-start", path, runnerStop) {
		t.Fatal("the lead's clean worktree must go once no other start claims it")
	}
	requireFolder(t, path, false)
	// The mark of a removed worktree stays until the lead's release is numbered.
	if _, err := claims.commitRelease("lead-start", func() (uint64, error) { return 2, nil }); err != nil {
		t.Fatal("number the release of the lead's start")
	}
	if len(claims.removing) != 0 {
		t.Fatal("the numbered release must clear the mark of its removal")
	}
}

// TestStage1WorktreeRemovalMark checks that no start claims or shares a folder while the release
// of another start removes it, by its path or by an alias, and that the folder is free again once
// the removal ends.
func TestStage1WorktreeRemovalMark(t *testing.T) {
	t.Parallel()
	const (
		accepted = linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
		changed  = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	)
	root := claimTestRoot(t)
	path := filepath.Join(root, "worktree")
	newClaimTestDirectory(t, path)
	alias := filepath.Join(root, "alias")
	if os.Symlink(path, alias) != nil {
		t.Fatal("make the alias of the worktree")
	}
	open := func(p string) *os.File { return openClaimTestDirectory(t, p) }

	var claims checkoutClaims
	if claims.claimFor("lead-start", "lead", "", path, open(path)) != accepted {
		t.Fatal("the lead must claim its worktree")
	}
	if claims.claimFor("worker-start", "worker-1", "lead", alias, open(alias)) != accepted {
		t.Fatal("a worker must share the lead's claim through an alias")
	}
	if claims.beginRemoval("lead-start", path) {
		t.Fatal("a folder that a worker claims through an alias must not be removed")
	}
	if _, err := claims.commitRelease("worker-start", func() (uint64, error) { return 1, nil }); err != nil {
		t.Fatal("number the release of the worker's start")
	}
	if !claims.beginRemoval("lead-start", path) {
		t.Fatal("a folder that only the releasing start claims may be removed")
	}
	if claims.shares("lead-start", "worker-2", "lead") {
		t.Fatal("a claim whose folder is being removed must not be shared")
	}
	if claims.claimFor("worker-2-start", "worker-2", "lead", alias, open(alias)) != changed {
		t.Fatal("no start may join a folder while it is being removed")
	}
	// A start that claims nothing, such as one recovered from the journal, finds the folder held
	// only by the mark of the first removal.
	var marked checkoutClaims
	if !marked.beginRemoval("lead-start", path) {
		t.Fatal("a folder that no start claims may be removed")
	}
	if marked.beginRemoval("other-start", path) {
		t.Fatal("a second removal of the same folder must wait for the first")
	}
	marked.endRemoval("lead-start")
	if !marked.beginRemoval("other-start", path) {
		t.Fatal("a removal may begin once the first removal ended")
	}
	claims.endRemoval("lead-start")
	if !claims.shares("lead-start", "worker-2", "lead") ||
		claims.claimFor("worker-2-start", "worker-2", "lead", path, open(path)) != accepted {
		t.Fatal("the folder must be free again once the removal ended")
	}
}

// TestStage1LeadWorktreeKeptForWorker checks the rule through the runner: a project's lead starts
// in a worktree made from its merge target, a worker works in the lead's worktree, and the stop of
// the lead keeps the worktree while the worker runs in it.
func TestStage1LeadWorktreeKeptForWorker(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("resolve the workspace's parent")
	}
	workspace := filepath.Join(root, "workspace")
	f := newRunnerFixture(t, build, 3, func(opts *Options) { opts.Workspace = workspace })
	main := f.repo(t, "main")
	exclude := filepath.Join(main, ".git", "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil ||
		os.WriteFile(exclude, []byte("lead-started\nworker-started\nstay\n"), 0o600) != nil {
		t.Fatal("ignore the scripted agents' markers")
	}
	f.git(t, main, "commit", "--quiet", "--allow-empty", "-m", "The first commit.")
	first := f.git(t, main, "rev-parse", "HEAD")
	f.git(t, main, "branch", "target")
	f.git(t, main, "commit", "--quiet", "--allow-empty", "-m", "The base branch moves on.")

	branch, point := "lgtm/project-ffffff", "target"
	lead := runnerStartCommand("lead", "start-lead", main, &first)
	lead.GetStartAgent().WorktreeBranch, lead.GetStartAgent().WorktreeStartPoint = &branch, &point
	f.script(t, "start-lead", acpAutoScript().turn(runnerGoal).mark("lead-started").
		reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	f.admit(t, lead, nil).require(t, runnerDone)
	path := filepath.Join(workspace, worktreesFolder, "lead")
	f.marker(t, path, "lead-started")
	if f.git(t, path, "rev-parse", "HEAD") != first {
		t.Fatal("the lead's branch must start at the head of its merge target")
	}

	worker := runnerStartCommand("worker-1", "start-worker", path, &first)
	shared := "lead"
	worker.GetStartAgent().SharedClaimAgentId = &shared
	f.script(t, "start-worker", acpAutoScript().turn(runnerGoal).mark("worker-started").
		reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	f.admit(t, worker, nil).require(t, runnerDone)
	f.marker(t, path, "worker-started")

	f.stop(t, "lead", "start-lead").require(t, runnerDone)
	if f.ended(t, "lead", "start-lead", runnerRun, runnerStop).GetWorktreeRemoved() {
		t.Fatal("the lead's end must keep the worktree in which its worker works")
	}
	requireFolder(t, path, true)

	f.stop(t, "worker-1", "start-worker").require(t, runnerDone)
	if f.ended(t, "worker-1", "start-worker", runnerRun, runnerStop).GetWorktreeRemoved() {
		t.Fatal("a worker in its lead's checkout never removes the lead's worktree")
	}
	requireFolder(t, path, true)
	if f.git(t, main, "symbolic-ref", "--short", "HEAD") != "main" {
		t.Fatal("the main checkout must keep its branch")
	}
}

func TestImportReplacementKeepsArchivedCheckout(t *testing.T) {
	t.Parallel()
	for _, advanced := range []bool{false, true} {
		f := newWorktreeFixture(t)
		const oldBranch = "lgtm-studio-import"
		old := f.request(oldBranch)
		old.AgentId, old.ImportLead, old.WorktreeStartPoint = "old-import", true, &f.head
		archived, reason := openWorktree(t.Context(), f.workspace, old.AgentId, old)
		if archived == nil {
			t.Fatal(reason)
		}
		defer archived.Dir.Close()
		if advanced {
			f.run(t, archived.Path, "commit", "--allow-empty", "-m", "Prior import")
		}
		tip := f.run(t, archived.Path, "rev-parse", "HEAD")
		next := f.request(oldBranch + "-0190a000-0000-7000-8000-000000000001")
		next.AgentId, next.ImportLead, next.WorktreeStartPoint = "next-import", true, &f.head
		current, reason := openWorktree(t.Context(), f.workspace, next.AgentId, next)
		if current == nil {
			t.Fatal(reason)
		}
		defer current.Dir.Close()
		if f.run(t, current.Path, "rev-parse", "HEAD") != f.head || f.run(t, archived.Path, "rev-parse", "HEAD") != tip || f.run(t, archived.Path, "branch", "--show-current") != oldBranch {
			t.Fatal("The replacement moved the old checkout or started at the wrong commit")
		}
	}
}

func TestImportWorktreeResumesAdvancedBranch(t *testing.T) {
	t.Parallel()
	for _, branch := range []string{"lgtm-studio-import", "lgtm-studio-import-0190a000-0000-7000-8000-000000000001"} {
		f := newWorktreeFixture(t)
		req := f.request(branch)
		req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &f.head
		initial, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
		if initial == nil {
			t.Fatal(reason)
		}
		initial.Dir.Close()
		f.run(t, initial.Path, "commit", "--allow-empty", "-m", "Guide")
		tip := f.run(t, initial.Path, "rev-parse", "HEAD")
		if !removeWorktree(nil, f.workspace, req.AgentId, initial.Path) {
			t.Fatal("worktree retained")
		}
		if checkout, _ := openWorktree(t.Context(), f.workspace, req.AgentId, req); checkout != nil {
			checkout.Dir.Close()
			t.Fatal("first launch accepted an advanced branch")
		}
		req.RecoverImportBranch = true
		resumed, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
		if resumed == nil {
			t.Fatal(reason)
		}
		resumed.Dir.Close()
		if f.run(t, resumed.Path, "rev-parse", "HEAD") != tip {
			t.Fatal("lost the guide commit")
		}
		if !removeWorktree(nil, f.workspace, req.AgentId, resumed.Path) {
			t.Fatal("worktree retained")
		}
		f.run(t, f.lead, "branch", "-f", branch, f.first)
		if checkout, _ := openWorktree(t.Context(), f.workspace, req.AgentId, req); checkout != nil {
			checkout.Dir.Close()
			t.Fatal("resumed an unrelated branch")
		}
		f.run(t, f.lead, "branch", "-D", branch)
		if checkout, _ := openWorktree(t.Context(), f.workspace, req.AgentId, req); checkout != nil {
			checkout.Dir.Close()
			t.Fatal("recreated a missing import branch during resume")
		}
	}
}

func TestImportWorktreePinsExistingBranch(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	const branch = "lgtm-studio-import"
	f.run(t, f.lead, "branch", branch, f.first)
	req := f.request(branch)
	req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &f.head
	if checkout, _ := openWorktree(t.Context(), f.workspace, req.AgentId, req); checkout != nil {
		checkout.Dir.Close()
		t.Fatal("import took over an unrelated branch")
	}
	req.WorktreeStartPoint = &f.first
	checkout, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
	if checkout == nil {
		t.Fatalf("verified branch refused: %v", reason)
	}
	checkout.Dir.Close()
	if f.run(t, checkout.Path, "rev-parse", "HEAD") != f.first {
		t.Fatal("wrong import base")
	}
}

func TestImportWorktreeContinuesAfterFullMerge(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	const branch = "lgtm-studio-import"
	current := f.run(t, f.lead, "branch", "--show-current")
	f.run(t, f.lead, "switch", "-c", branch)
	setup := `{"version":1,"source":"` + f.head + `","objects":{".lgtm/repository.md":"` + f.head + `"},"summary":"Imported"}`
	if err := os.Mkdir(filepath.Join(f.lead, ".lgtm"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.lead, ".lgtm", "studio.json"), []byte(setup+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.run(t, f.lead, "add", ".lgtm/studio.json")
	f.run(t, f.lead, "commit", "-m", "Imported setup")
	f.run(t, f.lead, "switch", current)
	f.run(t, f.lead, "merge", "--no-ff", "--no-edit", branch)
	merged := f.run(t, f.lead, "rev-parse", "HEAD")
	req := f.request(branch)
	req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &merged
	wt, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
	if wt == nil {
		t.Fatalf("Merged setup refused: %v", reason)
	}
	defer wt.Dir.Close()
	if f.run(t, wt.Path, "rev-parse", "HEAD") != merged || f.run(t, f.lead, "branch", "--show-current") != current {
		t.Fatal("Wrong base or changed original checkout")
	}
}

// GitHub merged the import that Studio published as one commit. The next import starts at that base,
// and the import's own commits stay under a reference.
func TestImportWorktreeContinuesAfterASquashedImport(t *testing.T) {
	t.Parallel()
	for _, changed := range []bool{false, true} {
		f := newWorktreeFixture(t)
		const branch = "lgtm-studio-import"
		current := f.run(t, f.lead, "branch", "--show-current")
		f.run(t, f.lead, "switch", "-c", branch)
		write := func(name, content string) string {
			t.Helper()
			file := filepath.Join(f.lead, name)
			if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(content+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			f.run(t, f.lead, "add", name)
			f.run(t, f.lead, "commit", "-m", name)
			return f.run(t, f.lead, "rev-parse", "HEAD")
		}
		guide := write(".lgtm/repository.md", "The guide")
		tip := write(".lgtm/studio.json", `{"version":1,"source":"`+guide+`","objects":{".lgtm/repository.md":"`+f.run(t, f.lead, "rev-parse", "HEAD:.lgtm/repository.md")+`"},"summary":"Imported"}`)
		published := f.run(t, f.lead, "commit-tree", tip+"^{tree}", "-p", f.head, "-m", "Import")
		if changed {
			tip = write(".lgtm/repository.md", "Work that nobody published")
		}
		f.run(t, f.lead, "switch", current)
		f.run(t, f.lead, "merge", "--no-ff", "--no-edit", published)
		merged := f.run(t, f.lead, "rev-parse", "HEAD")
		if !mergedImportSetup(t.Context(), worktreeGit(), f.lead, published, merged) {
			t.Fatal("The published commit is not recognized.")
		}
		req := f.request(branch)
		req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &merged
		wt, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
		if changed {
			if wt != nil || f.run(t, f.lead, "rev-parse", branch) != tip {
				t.Fatal("A branch with unpublished work was taken over.")
			}
			continue
		}
		if wt == nil {
			t.Fatalf("The squashed import is refused: %v", reason)
		}
		defer wt.Dir.Close()
		if f.run(t, wt.Path, "rev-parse", "HEAD") != merged || f.run(t, f.lead, "rev-parse", "refs/lgtm/delivered/"+tip) != tip {
			t.Fatal("The next import has the wrong base or lost the commits of the last.")
		}
	}
}

// A resumed import opens its saved worktree. Recreating it as a first launch
// would refuse the branch once the lead has integrated any team's commits.
func TestImportWorktreeSurvivesRunnerUpdate(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	req := f.request("lgtm-studio-import")
	req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &f.head
	wt, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
	if wt == nil {
		t.Fatalf("import refused: %v", reason)
	}
	path := wt.Path
	wt.Dir.Close()
	f.run(t, path, "commit", "--allow-empty", "-m", "Integrate team work")
	tip := f.run(t, path, "rev-parse", "HEAD")
	var mu sync.Mutex
	var claims checkoutClaims
	if claims.claimFor("start", req.AgentId, "", path, openClaimTestDirectory(t, path)) != 0 {
		t.Fatal("could not claim the lead's checkout")
	}
	if releaseWorktree(&mu, &claims, nil, f.workspace, req.AgentId, "start", path, reasonRunnerUpdated) {
		t.Fatal("runner update removed the advanced import checkout")
	}
	if len(claims.removing) != 0 || f.run(t, path, "rev-parse", "HEAD") != tip || tip == f.head {
		t.Fatal("the checkout must stay available at its advanced commit")
	}
	if _, err := claims.commitRelease("start", func() (uint64, error) { return 1, nil }); err != nil {
		t.Fatal(err)
	}
	if retry, _ := openWorktree(t.Context(), f.workspace, req.AgentId, req); retry != nil {
		retry.Dir.Close()
		t.Fatal("a fresh launch must still refuse a branch beyond the pinned commit")
	}
}

func TestImportWorktreeRefresh(t *testing.T) {
	f := newWorktreeFixture(t)
	req := f.request("lgtm-studio-import")
	req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &f.first
	tree, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
	if tree == nil {
		t.Fatal(reason)
	}
	defer tree.Dir.Close()
	req.ImportRefreshCommit = f.head
	advance := func() bool {
		return refreshImportWorktree(t.Context(), f.workspace, req.AgentId, tree, req, "") == importRefreshReady
	}
	dirty := filepath.Join(tree.Path, "unsaved")
	if err := os.WriteFile(dirty, []byte("mine"), 0600); err != nil {
		t.Fatal(err)
	}
	if !advance() || f.run(t, tree.Path, "rev-parse", "HEAD") != f.head {
		t.Fatal("refresh missed the watched commit")
	}
	if data, err := os.ReadFile(dirty); err != nil || string(data) != "mine" {
		t.Fatal("refresh lost the untracked file", err)
	}
	req.CheckoutRecovery = &linkv1.CheckoutRecovery{Branch: req.GetWorktreeBranch()}
	req.WorktreeBranch = nil
	req.ImportRefreshCommit = f.first
	if !advance() || f.run(t, tree.Path, "rev-parse", "HEAD") != f.head {
		t.Fatal("retry lost newer work")
	}
	req.TeamLead = true
	if advance() {
		t.Fatal("a team lead refreshed the import")
	}
}

func TestImportWorktreeDivergedPartial(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		f := newWorktreeFixture(t)
		req := f.request("lgtm-studio-import")
		req.AgentId, req.ImportLead, req.WorktreeStartPoint = "lead-import", true, &f.head
		tree, reason := openWorktree(t.Context(), f.workspace, req.AgentId, req)
		if tree == nil {
			t.Fatal(reason)
		}
		defer tree.Dir.Close()
		commit := func(dir, path, content string) string {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, path), []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			f.run(t, dir, "add", path)
			f.run(t, dir, "commit", "-qm", content)
			return f.run(t, dir, "rev-parse", "HEAD")
		}
		partial := commit(tree.Path, "guide", "partial")
		path := "product"
		if conflict {
			path = "guide"
		}
		req.ImportRefreshCommit = commit(f.lead, path, "outside")
		advance := func() importRefreshOutcome {
			return refreshImportWorktree(t.Context(), f.workspace, req.AgentId, tree, req, "")
		}
		if conflict {
			if advance() != importRefreshConflict || advance() != importRefreshConflict || f.run(t, tree.Path, "rev-parse", "HEAD") != partial || f.run(t, tree.Path, "ls-files", "-u") == "" {
				t.Fatal("the lead needs the unresolved merge on this start and on retry")
			}
			previous := req.ImportRefreshCommit
			req.ImportRefreshCommit = commit(f.lead, "later", "newer")
			if advance() != importRefreshConflict || f.run(t, tree.Path, "rev-parse", "MERGE_HEAD") != previous {
				t.Fatal("a later refresh must leave the unfinished merge with the lead")
			}
			goal := importRefreshGoal("Resume the guide.", req.ImportRefreshCommit)
			if !strings.Contains(goal, "conflict") || !strings.Contains(goal, req.ImportRefreshCommit) || !strings.HasSuffix(goal, "Resume the guide.") {
				t.Fatal("the lead needs the conflict notice, latest revision and original goal")
			}
			req.ImportRefreshCommit = f.head
			if advance() != importRefreshConflict {
				t.Fatal("an ancestor check hid the unfinished merge")
			}
			continue
		}
		draft := filepath.Join(tree.Path, "guide")
		if err := os.WriteFile(draft, []byte("draft"), 0600); err != nil {
			t.Fatal(err)
		}
		collision := filepath.Join(tree.Path, path)
		if err := os.WriteFile(collision, []byte("mine"), 0600); err != nil {
			t.Fatal(err)
		}
		if advance() != importRefreshRefused || f.run(t, tree.Path, "rev-parse", "HEAD") != partial {
			t.Fatal("Git must refuse to overwrite an untracked file")
		}
		if data, err := os.ReadFile(collision); err != nil || string(data) != "mine" {
			t.Fatal("refresh lost the conflicting file", err)
		}
		if err := os.Remove(collision); err != nil {
			t.Fatal(err)
		}
		if advance() != importRefreshReady {
			t.Fatal("diverged Partial refused")
		}
		if data, err := os.ReadFile(draft); err != nil || string(data) != "draft" {
			t.Fatal("refresh lost the unrelated guide edit", err)
		}
		merged := f.run(t, tree.Path, "rev-parse", "HEAD")
		if f.run(t, tree.Path, "rev-parse", "HEAD^1") != partial || f.run(t, tree.Path, "rev-parse", "HEAD^2") != req.ImportRefreshCommit || advance() != importRefreshReady || f.run(t, tree.Path, "rev-parse", "HEAD") != merged || f.run(t, f.lead, "rev-parse", "HEAD") != req.ImportRefreshCommit {
			t.Fatal("lost partial work or moved the base")
		}
	}
}
