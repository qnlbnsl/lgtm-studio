package linktest

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// G13 checks that a linked worktree can commit while a project read-only folder cannot expose
// the main checkout outside the owner's home.
func TestIsolationExternalCheckout(t *testing.T) {
	t.Parallel()
	const goal, task = "external checkout goal", "external checkout worker"
	const work, contents = "worker.txt", "the worker's commit\n"
	f := newIsolationFixture(t, isolationBubblewrap(t))
	mainFile := filepath.Join(f.checkout, "main-only.txt")
	safe := filepath.Join(f.home, ".cargo")
	safeFile := filepath.Join(safe, "shared.txt")
	if err := os.Mkdir(safe, 0o700); err != nil {
		t.Fatal(err)
	}
	const mainContents, safeContents = "main checkout only\n", "shared read-only contents\n"
	for path, contents := range map[string]string{mainFile: mainContents, safeFile: safeContents} {
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.plan = func(id string, start *linkv1.StartAgent, _ bool) isolationConfig {
		switch f.goalOf(start) {
		case goal:
			return f.config(id, start, []isolationAction{
				isoWait("begin-worker"),
				isoCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
				isoText("the worker started"),
			})
		case task:
			return f.config(id, start, []isolationAction{isoChecks("worker",
				isoRead(mainFile), isoWrite(mainFile, "must stay hidden"),
				isoRead(safeFile), isoWrite(safeFile, "must stay read-only"),
				isoWrite(work, contents), isoRun("git", "add", work),
				isoRun("git", "commit", "--quiet", "-m", "The worker's external checkout commit"),
			), isoText("the worker tried")})
		}
		return f.config(id, start)
	}
	lead, leadStart, project := f.leadOn(t, f.repositoryID, goal)
	if err := f.updateFolders(t.Context(), project, filepath.Dir(f.checkout), safe); err != nil {
		t.Fatalf("The project refused the read-only folders: %v", err)
	}
	f.release(t, leadStart, "begin-worker")
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart, _ := f.startAgentOf(t, worker.GetId())
	tried := f.outcomes(t, workerStart, "worker")
	requireOutcomes(t, tried, isolationNoEntry, isolationReadOnly, "", isolationReadOnly, "", "", "")
	if tried[2].Text != safeContents {
		t.Errorf("The safe read-only file read back as %q, want %q.", tried[2].Text, safeContents)
	}
	if data, err := os.ReadFile(mainFile); err != nil || string(data) != mainContents {
		t.Errorf("The main checkout file read back as %q, %v, want %q.", data, err, mainContents)
	}
	folder := f.worktreeOf(t, worker.GetId()).GetWorktreePath()
	if got := sprintSevenGit(t, folder, "show", "HEAD:"+work); got+"\n" != contents {
		t.Errorf("The linked worktree committed %q, want %q.", got, contents)
	}
}
