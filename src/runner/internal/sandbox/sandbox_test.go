package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// layout is a machine in a temporary folder: the owner's home with the runner's state folder
// inside it, a repository with a main checkout and a worktree, and the owner's private files.
type layout struct {
	root, home, state, main, worktree, gitFolder string
	spec                                         Spec
}

func newLayout(t *testing.T) layout {
	t.Helper()
	return newLayoutAt(t, t.TempDir())
}

func newLayoutAt(t *testing.T, root string) layout {
	t.Helper()
	l := layout{root: root, home: filepath.Join(root, "home")}
	l.state = filepath.Join(l.home, ".local", "state", "lgtm-runner")
	l.main = filepath.Join(l.home, "lgtm", "repositories", "app")
	l.worktree = filepath.Join(l.home, "lgtm", "repositories", "worktrees", "agent-1")
	l.gitFolder = filepath.Join(l.main, ".git")
	for _, dir := range []string{
		l.state, filepath.Join(l.gitFolder, "hooks"), filepath.Join(l.gitFolder, "worktrees", "agent-1"), l.worktree,
		filepath.Join(l.home, ".ssh"), filepath.Join(l.home, ".claude"), filepath.Join(l.home, ".local", "bin"),
		filepath.Join(l.home, ".local", "share", "tool", "versions"), filepath.Join(l.home, ".cargo", "bin"),
		filepath.Join(l.state, "adapter", "claude", "entry"), filepath.Join(l.state, "harness-homes", "agent-1"),
		filepath.Join(l.state, "sign-ins", "codex", "s-1"), filepath.Join(l.root, "run"),
	} {
		mustMkdir(t, dir)
	}
	writeFile(t, filepath.Join(l.gitFolder, "config"), "[core]\n")
	writeFile(t, filepath.Join(l.gitFolder, "worktrees", "agent-1", "commondir"), "../..\n")
	writeFile(t, filepath.Join(l.worktree, ".git"), "gitdir: "+filepath.Join(l.gitFolder, "worktrees", "agent-1")+"\n")
	writeFile(t, filepath.Join(l.home, ".ssh", "known_hosts"), "host key\n")
	writeFile(t, filepath.Join(l.home, ".ssh", "id_test"), "private\n")
	writeFile(t, filepath.Join(l.home, ".local", "share", "tool", "versions", "tool"), "#!/bin/sh\n")
	if err := os.Symlink(filepath.Join(l.home, ".local", "share", "tool", "versions", "tool"),
		filepath.Join(l.home, ".local", "bin", "tool")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(l.state, "adapter", "claude", "entry", "claude-agent-acp"), "adapter")
	writeFile(t, filepath.Join(l.root, "run", "lgtm-runner"), "client")
	writeFile(t, GitConfigFile(l.state), "[user]\n")
	l.spec = Spec{
		StateFolder:        l.state,
		Home:               l.home,
		StartID:            "start-1",
		AgentID:            "agent-1",
		AgentFolder:        l.worktree,
		GitFolder:          l.gitFolder,
		SearchPath:         filepath.Join(l.home, ".local", "bin") + ":/usr/bin",
		Members:            []string{filepath.Join(l.state, "adapter", "claude", "entry", "claude-agent-acp")},
		RunnerProgram:      filepath.Join(l.root, "run", "lgtm-runner"),
		ToolSocket:         filepath.Join(l.root, "run", "t.sock"),
		HarnessFolder:      filepath.Join(l.state, "harness-homes", "agent-1"),
		CodexSessionFolder: filepath.Join(l.state, "sign-ins", "codex", "s-1"),
		SSHAuthSocket:      filepath.Join(l.root, "run", "agent.sock"),
		ReadOnlyFolders:    []string{"~/.cargo", filepath.Join(l.root, "missing")},
	}
	return l
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	mustMkdir(t, filepath.Dir(path))
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// rowAt returns the last row whose target is path, which is the one that the sandbox shows.
func rowAt(plan *Plan, path string) (Row, bool) {
	for i := len(plan.Rows) - 1; i >= 0; i-- {
		if plan.Rows[i].Target == path {
			return plan.Rows[i], true
		}
	}
	return Row{}, false
}

func TestPlanShowsOnlyTheAgentsAttachmentsReadOnly(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	root := filepath.Join(l.state, "attachments")
	own := filepath.Join(root, "agent-1")
	other := filepath.Join(root, "agent-2")
	writeFile(t, filepath.Join(own, "1", "1.txt"), "own attachment")
	writeFile(t, filepath.Join(other, "1", "1.txt"), "another agent's attachment")
	l.spec.AttachmentsFolder = own

	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	if row, ok := rowAt(plan, own); !ok || row.Kind != RowBind || row.Source != own || row.Writable {
		t.Errorf("attachments row = %+v, found = %v; want a read-only bind at %q", row, ok, own)
	}
	for _, row := range plan.Rows {
		if row.Kind != RowBind && row.Kind != RowBindFD {
			continue
		}
		source := row.Source
		if row.Kind == RowBindFD && source == "" {
			source = row.Target
		}
		if source != "" && within(other, source) {
			t.Errorf("a row exposes another agent's attachments: %+v", row)
		}
	}
}

// TestPlanShowsEveryRowOfThePathsTable checks each row of the design's paths table, and that the
// rest of the owner's home and of the state folder is shown by no row.
func TestPlanShowsEveryRowOfThePathsTable(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()

	// Bubblewrap shows a Git config that says that the main checkout is hidden (issue 2572).
	configSource, configKind := "", RowData
	if platformKind != KindBubblewrap {
		configSource, configKind = filepath.Join(l.gitFolder, "config"), RowBind
	}
	want := []struct {
		target, source string
		kind           RowKind
		writable       bool
	}{
		{"/proc", "", RowProc, false},
		{"/dev", "", RowDev, true},
		{"/tmp", TempFolder(l.state, "start-1"), RowBind, true},
		{"/var/tmp", "/tmp", RowSymlink, false},
		{l.home, HomeFolder(l.state, l.spec.AgentID), RowBind, true},
		{filepath.Join(l.home, ".gitconfig"), GitConfigFile(l.state), RowBind, false},
		{filepath.Join(l.home, ".ssh", "known_hosts"), filepath.Join(l.home, ".ssh", "known_hosts"), RowBind, false},
		{filepath.Join(l.home, ".local", "bin"), filepath.Join(l.home, ".local", "bin"), RowBind, false},
		{filepath.Join(l.home, ".local", "share", "tool", "versions"), filepath.Join(l.home, ".local", "share", "tool", "versions"), RowBind, false},
		{l.spec.Members[0], l.spec.Members[0], RowBind, false},
		{l.spec.RunnerProgram, l.spec.RunnerProgram, RowBind, false},
		{l.spec.ToolSocket, l.spec.ToolSocket, RowBind, true},
		{l.worktree, "", RowBindFD, true},
		{l.gitFolder, l.gitFolder, RowBind, true},
		{filepath.Join(l.gitFolder, "worktrees"), filepath.Join(l.gitFolder, "worktrees"), RowBind, false},
		{filepath.Join(l.gitFolder, "config"), configSource, configKind, false},
		{filepath.Join(l.gitFolder, "hooks"), filepath.Join(l.gitFolder, "hooks"), RowBind, false},
		{l.spec.HarnessFolder, l.spec.HarnessFolder, RowBind, true},
		{l.spec.CodexSessionFolder, l.spec.CodexSessionFolder, RowBind, true},
		{l.spec.SSHAuthSocket, l.spec.SSHAuthSocket, RowBind, true},
		{filepath.Join(l.home, ".cargo"), "", RowBindFD, false},
		// The main checkout holds only the Git folder, read-only, and its last row says so.
		{l.main, "", RowRemountRO, false},
	}
	for _, w := range want {
		row, ok := rowAt(plan, w.target)
		if !ok {
			t.Errorf("no row shows %s", w.target)
			continue
		}
		if row.Kind != w.kind || row.Writable != w.writable || (w.source != "" && row.Source != w.source) {
			t.Errorf("row of %s = %+v, want kind %v, source %q, writable %v", w.target, row, w.kind, w.source, w.writable)
		}
		if row.Kind == RowBindFD && row.File == nil {
			t.Errorf("row of %s binds no descriptor", w.target)
		}
	}
	if _, err := os.Stat(TempFolder(l.state, "start-1")); err != nil {
		t.Errorf("the start's temporary folder was not made: %v", err)
	}

	// The configuration and the hooks of the Git folder are mounted again after the Git folder, so
	// that they stay read-only (rule 14).
	index := func(target string) int {
		return slices.IndexFunc(plan.Rows, func(r Row) bool { return r.Target == target })
	}
	if index(filepath.Join(l.gitFolder, "worktrees")) < index(l.gitFolder) ||
		index(filepath.Join(l.gitFolder, "config")) < index(l.gitFolder) ||
		index(filepath.Join(l.gitFolder, "hooks")) < index(l.gitFolder) {
		t.Errorf("a read-only Git path was mounted before the Git folder")
	}
	// The agent home comes before every row inside the home folder, so that they lie over it.
	if index(l.home) > index(filepath.Join(l.home, ".gitconfig")) || index(l.home) > index(l.worktree) {
		t.Errorf("the agent home is mounted after a row inside it")
	}

	// Nothing else of the owner's home and nothing else of the state folder is shown (rules 9, 10).
	allowed := map[string]bool{}
	for _, w := range want {
		allowed[w.target] = true
	}
	for _, row := range plan.Rows {
		if allowed[row.Target] || !strings.HasPrefix(row.Target, l.home+"/") && row.Target != l.home {
			continue
		}
		t.Errorf("unexpected row inside the home folder: %+v", row)
	}
	if i := index(l.main); i < 0 || plan.Rows[i].Kind != RowTmpfs || i > index(l.gitFolder) {
		t.Errorf("the main checkout is not an empty folder before the Git folder")
	}
	for _, hidden := range []string{filepath.Join(l.home, ".ssh"), filepath.Join(l.home, ".claude"), l.state} {
		if _, ok := rowAt(plan, hidden); ok {
			t.Errorf("%s is shown", hidden)
		}
	}

	if !slices.Contains(plan.Skipped, filepath.Join(l.root, "missing")) {
		t.Errorf("Skipped = %v, want the missing read-only folder", plan.Skipped)
	}
	if plan.Dir != l.worktree {
		t.Errorf("Dir = %q, want the agent's folder", plan.Dir)
	}
	for _, name := range []string{"TMPDIR=/tmp", "TMP=/tmp", "TEMP=/tmp"} {
		if !slices.Contains(plan.Env, name) {
			t.Errorf("Env = %v, want %s", plan.Env, name)
		}
	}
}

// TestPlanKeepsOptionalRowsOut checks that a row whose source is absent is left out: no Git folder
// outside the agent's folder, no Codex session, no agent socket, no known hosts.
func TestPlanKeepsOptionalRowsOut(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	spec := l.spec
	spec.AgentFolder, spec.GitFolder = l.main, l.gitFolder
	spec.CodexSessionFolder, spec.SSHAuthSocket, spec.ReadOnlyFolders = "", "", nil
	if err := os.Remove(filepath.Join(l.home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
	plan, err := NewPlan(spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	if row, ok := rowAt(plan, l.gitFolder); ok {
		t.Errorf("a Git folder inside the agent's folder has its own row: %+v", row)
	}
	// Inside the agent's folder, config and hooks are still read-only (part 5's repository agent).
	if row, ok := rowAt(plan, filepath.Join(l.gitFolder, "config")); !ok || row.Writable {
		t.Errorf("config of a Git folder inside the agent's folder = %+v, %v; want read-only", row, ok)
	}
	for _, absent := range []string{filepath.Join(l.home, ".ssh", "known_hosts"), l.spec.CodexSessionFolder, l.spec.SSHAuthSocket} {
		if row, ok := rowAt(plan, absent); ok {
			t.Errorf("row %+v is shown without its source", row)
		}
	}
}

// TestPlanRefusesReadOnlyFoldersThatExposeTheHomeOrStateFolder checks rules 51a to 51c on the
// runner's side: a folder that would show the owner's home or the state folder is not mounted.
func TestPlanRefusesReadOnlyFoldersThatExposeTheHomeOrStateFolder(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	link := filepath.Join(l.root, "link-to-home")
	if err := os.Symlink(l.home, link); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{
		"/", "~", "~/", l.home, filepath.Dir(l.home), filepath.Join(l.home, ".local"), l.state,
		filepath.Join(l.state, "adapter"), "relative/path", l.home + "/.cargo/../.ssh", link,
	} {
		spec := l.spec
		spec.ReadOnlyFolders = []string{folder}
		plan, err := NewPlan(spec)
		if err != nil {
			t.Fatalf("NewPlan(%q): %v", folder, err)
		}
		for _, row := range plan.Rows {
			if row.Kind == RowBindFD && !row.Writable {
				t.Errorf("read-only folder %q was mounted at %s", folder, row.Target)
			}
		}
		if !slices.Contains(plan.Refused, folder) {
			t.Errorf("Refused = %v, want %q", plan.Refused, folder)
		}
		plan.Close()
	}
}

func TestPlanChecksPathAliasesAgainstTheRealHomeAndState(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(root, "alias")
	real := filepath.Join(root, "real")
	mustMkdir(t, real)
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	l := newLayoutAt(t, alias)
	link := filepath.Join(l.root, "link-to-home")
	stateSubfolder := filepath.Join(real, "home", ".local", "state", "lgtm-runner", "adapter")
	searchLink := filepath.Join(l.home, "state-on-path")
	for from, to := range map[string]string{link: l.home, searchLink: stateSubfolder} {
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	l.spec.ReadOnlyFolders = append(l.spec.ReadOnlyFolders, link, stateSubfolder)
	l.spec.SearchPath += string(os.PathListSeparator) + searchLink
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	for _, path := range []string{link, stateSubfolder} {
		if !slices.Contains(plan.Refused, path) {
			t.Errorf("Refused = %v, want %q", plan.Refused, path)
		}
	}
	for _, path := range []string{link, stateSubfolder, searchLink} {
		if _, ok := rowAt(plan, path); ok {
			t.Errorf("the plan shows %s", path)
		}
	}
	versions := filepath.Join(l.home, ".local", "share", "tool", "versions")
	if row, ok := rowAt(plan, versions); !ok || row.Kind != RowBind || row.Source != versions || row.Writable {
		t.Errorf("the companion folder at %s has row %+v, found %t, want a read-only bind", versions, row, ok)
	}
}

func TestGitCommonFolder(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	for folder, want := range map[string]string{l.worktree: l.gitFolder, l.main: l.gitFolder} {
		got, err := GitCommonFolder(folder)
		if err != nil || got != want {
			t.Errorf("GitCommonFolder(%s) = %q, %v; want %q", folder, got, err, want)
		}
	}
	if got, err := GitCommonFolder(l.home); err == nil {
		t.Errorf("GitCommonFolder of a folder without Git = %q, want an error", got)
	}
}

func TestTempFolderIsNewForEachStart(t *testing.T) {
	t.Parallel()
	a, b := TempFolder("/state", "start-1"), TempFolder("/state", "start-2")
	if a == b || a != TempFolder("/state", "start-1") || filepath.Dir(a) != "/state/sandbox/tmp" {
		t.Errorf("TempFolder = %q and %q", a, b)
	}
}

// TestPlanShowsTheSigningKeyReadOnly checks the decision of 2026-12-07: a start that signs its
// commits sees the machine's signing key read-only, and nothing else of its folder.
func TestPlanShowsTheSigningKeyReadOnly(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	key := filepath.Join(l.state, "signing", "id_ed25519")
	writeFile(t, key, "private key")
	writeFile(t, filepath.Join(l.state, "signing", "other"), "other")
	l.spec.SigningKey = key
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	if row, ok := rowAt(plan, key); !ok || row.Kind != RowBind || row.Source != key || row.Writable {
		t.Errorf("signing key row = %+v, found = %v; want a read-only bind at %q", row, ok, key)
	}
	if _, ok := rowAt(plan, filepath.Join(l.state, "signing")); ok {
		t.Error("the plan shows the whole folder of the signing key")
	}
}

func TestSharedRegistryReadOnly(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"own", "shared", "read-only", "wrong-backlink", "main-before-first-team"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLayout(t)
			registry := filepath.Join(l.gitFolder, "worktrees")
			own := filepath.Join(registry, "agent-1")
			dot := filepath.Join(l.worktree, ".git")
			writeFile(t, filepath.Join(own, "gitdir"), dot+"\n")
			writeFile(t, filepath.Join(own, "locked"), "managed\n")
			switch name {
			case "shared":
				l.spec.AgentID = "builder"
			case "read-only":
				l.spec.ReadOnlyCheckout = true
			case "wrong-backlink":
				writeFile(t, filepath.Join(own, "gitdir"), filepath.Join(l.home, "other", ".git")+"\n")
			case "main-before-first-team":
				l.spec.AgentFolder = l.main
				if err := os.Rename(registry, registry+"-old"); err != nil {
					t.Fatal(err)
				}
			}
			plan, err := NewPlan(l.spec)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			if name == "read-only" {
				if row, ok := rowAt(plan, l.gitFolder); !ok || row.Writable {
					t.Fatal("read-only Git folder became writable")
				}
			} else if row, ok := rowAt(plan, registry); !ok || row.Writable {
				t.Fatal("registry must be read-only")
			}
			wantOwn := name == "own" || name == "shared"
			if row, ok := rowAt(plan, own); (ok && row.Writable) != wantOwn {
				t.Fatalf("wrong private grant for %s", name)
			}
			if wantOwn {
				for _, path := range []string{dot, filepath.Join(own, "gitdir"), filepath.Join(own, "commondir"), filepath.Join(own, "locked")} {
					if row, ok := rowAt(plan, path); !ok || row.Writable {
						t.Fatalf("registration is writable: %s", path)
					}
				}
			}
		})
	}
}
