package sandbox

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

func TestBubblewrapLoopbackOnly(t *testing.T) {
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	plan.LoopbackOnly = true
	cmd, err := BubblewrapCommand("/usr/bin/bwrap", plan, []string{"/adapter"})
	if err != nil || !slices.Contains(cmd.Args, "--unshare-net") || slices.Contains(cmd.Args, "--share-net") {
		t.Fatal("the local harness would have host networking")
	}
}

func TestBubblewrapCommandLine(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	cmd, err := BubblewrapCommand("/usr/bin/bwrap", plan, []string{"/adapter", "--flag"})
	if err != nil {
		t.Fatalf("BubblewrapCommand: %v", err)
	}
	if cmd.Path != "/usr/bin/bwrap" || cmd.Args[0] != "/usr/bin/bwrap" {
		t.Fatalf("Path %q, Args[0] %q", cmd.Path, cmd.Args[0])
	}
	args := cmd.Args[1:]
	// Rules 19 to 22: own namespaces of processes, communication and host name, the end with the
	// guard's leader, and no new session. The network stays shared in sprint A (rule 24).
	for _, flag := range []string{"--unshare-pid", "--unshare-ipc", "--unshare-uts", "--die-with-parent"} {
		if !slices.Contains(args, flag) {
			t.Errorf("command line lacks %s: %v", flag, args)
		}
	}
	for _, flag := range []string{"--new-session", "--unshare-net", "--unshare-all", "--hostname", "--disable-userns"} {
		if slices.Contains(args, flag) {
			t.Errorf("command line has %s", flag)
		}
	}
	dash := slices.Index(args, "--")
	if dash < 0 || !slices.Equal(args[dash+1:], []string{"/adapter", "--flag"}) {
		t.Fatalf("the command does not follow --: %v", args)
	}
	options := strings.Join(args[:dash], " ")
	for _, part := range []string{
		"--proc /proc", "--dev /dev", "--bind " + TempFolder(l.state, "start-1") + " /tmp", "--symlink /tmp /var/tmp",
		"--bind " + HomeFolder(l.state, l.spec.AgentID) + " " + l.home,
		"--ro-bind " + GitConfigFile(l.state) + " " + filepath.Join(l.home, ".gitconfig"),
		"--bind " + l.gitFolder + " " + l.gitFolder,
		"--chdir " + l.worktree,
	} {
		if !strings.Contains(options, part) {
			t.Errorf("command line lacks %q:\n%s", part, options)
		}
	}
	// Each descriptor row names the descriptor that the child receives: 3 and up, in order.
	fds := 0
	for i, arg := range args[:dash] {
		if arg == "--bind-fd" || arg == "--ro-bind-fd" || arg == "--ro-bind-data" {
			if want := strconv.Itoa(3 + fds); args[i+1] != want {
				t.Errorf("descriptor %d is %s, want %s", fds, args[i+1], want)
			}
			fds++
		}
	}
	if fds != 3 || len(cmd.ExtraFiles) != 3 {
		t.Errorf("descriptor rows %d, extra files %d; want 3 and 3", fds, len(cmd.ExtraFiles))
	}
	for _, part := range []string{"--ro-bind-fd 3 " + filepath.Join(l.home, ".cargo"), "--bind-fd 4 " + l.worktree,
		"--ro-bind-data 5 " + filepath.Join(l.gitFolder, "config")} {
		if !strings.Contains(options, part) {
			t.Errorf("command line lacks %q:\n%s", part, options)
		}
	}
	// The main checkout is an empty folder before the Git folder lies in it, and read-only after.
	tmpfs, git, remount := strings.Index(options, "--tmpfs "+l.main+" "), strings.Index(options, "--bind "+l.gitFolder),
		strings.Index(options, "--remount-ro "+l.main)
	if tmpfs < 0 || git < tmpfs || remount < git {
		t.Errorf("the main checkout is not an empty read-only folder around the Git folder:\n%s", options)
	}
}

func TestChooseBubblewrap(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pinned := filepath.Join(dir, "bwrap")
	writeFile(t, pinned, "#!/bin/sh\n")
	if err := os.Chmod(pinned, 0o500); err != nil {
		t.Fatal(err)
	}
	// /usr/bin/env stands for a bubblewrap of the system: a file of root in folders of root.
	if got, ok := chooseBubblewrap("/usr/bin/env", pinned); !ok || got != "/usr/bin/env" {
		t.Errorf("a trusted program of the system: %q, %v", got, ok)
	}
	// A program of the system that the owner can replace is not trusted (rule 6), so the pinned
	// copy runs (rule 7).
	untrusted := filepath.Join(dir, "usr-bin-bwrap")
	writeFile(t, untrusted, "#!/bin/sh\n")
	if got, ok := chooseBubblewrap(untrusted, pinned); !ok || got != pinned {
		t.Errorf("an untrusted program of the system: %q, %v; want the pinned copy", got, ok)
	}
	if got, ok := chooseBubblewrap(filepath.Join(dir, "absent"), pinned); !ok || got != pinned {
		t.Errorf("no program of the system: %q, %v; want the pinned copy", got, ok)
	}
	if got, ok := chooseBubblewrap(filepath.Join(dir, "absent"), filepath.Join(dir, "absent-too")); ok {
		t.Errorf("no program at all: %q, want none", got)
	}
}

// TestSandboxConfinesAShell runs a shell in a real bubblewrap with the plan of a worker start and
// checks the rows of the paths table from inside.
func TestSandboxConfinesAShell(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	program := testBubblewrap(t)
	l := newLayout(t)
	spec := l.spec
	spec.ToolSocket, spec.SSHAuthSocket = "", ""
	spec.SearchPath = "/usr/bin:/bin"
	plan, err := NewPlan(spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	script := `
cat "$HOME/.ssh/id_test" 2>/dev/null && echo LEAK-ssh-key
test -e "$HOME/.claude" && echo LEAK-claude
test -e "$STATE/adapter/claude/entry/claude-agent-acp" || echo FAIL-member
test -e "$STATE/sandbox/gitconfig" && echo LEAK-state
grep -q 'host key' "$HOME/.ssh/known_hosts" || echo FAIL-known-hosts
grep -q user "$HOME/.gitconfig" || echo FAIL-gitconfig
echo x > "$HOME/.gitconfig" 2>/dev/null && echo LEAK-gitconfig-write
echo x > "$WORKTREE/written" || echo FAIL-worktree-write
echo x > "$MAIN/written" 2>/dev/null && echo LEAK-main-write
echo x > "$GIT/objects-written" || echo FAIL-git-write
echo x >> "$GIT/config" 2>/dev/null && echo LEAK-git-config
echo x > "$GIT/hooks/pre-commit" 2>/dev/null && echo LEAK-git-hooks
echo x > "$HOME/.cargo/written" 2>/dev/null && echo LEAK-read-only-folder
echo x > "$HOME/home-written" || echo FAIL-home-write
echo x > /tmp/tmp-written || echo FAIL-tmp-write
test "$(readlink /var/tmp)" = /tmp || echo FAIL-var-tmp
n=0; for p in /proc/[0-9]*; do n=$((n+1)); done; test "$n" -le 3 || echo "LEAK-processes-$n"
echo DONE`
	cmd, err := BubblewrapCommand(program, plan, []string{"/bin/sh", "-c", script})
	if err != nil {
		t.Fatalf("BubblewrapCommand: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	run := exec.CommandContext(ctx, cmd.Path, cmd.Args[1:]...)
	run.ExtraFiles = cmd.ExtraFiles
	run.Env = append([]string{"PATH=/usr/bin:/bin", "HOME=" + l.home, "STATE=" + l.state, "WORKTREE=" + l.worktree,
		"MAIN=" + l.main, "GIT=" + l.gitFolder}, plan.Env...)
	var out bytes.Buffer
	run.Stdout, run.Stderr = &out, &out
	if err := run.Run(); err != nil {
		t.Fatalf("sandbox: %v\n%s", err, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "DONE") || strings.Contains(text, "LEAK") || strings.Contains(text, "FAIL") {
		t.Fatalf("inside the sandbox:\n%s", text)
	}
	// What the agent wrote reached its own folders on the host, and nothing else.
	for path, want := range map[string]bool{
		filepath.Join(l.worktree, "written"):                               true,
		filepath.Join(l.gitFolder, "objects-written"):                      true,
		filepath.Join(HomeFolder(l.state, l.spec.AgentID), "home-written"): true,
		filepath.Join(TempFolder(l.state, "start-1"), "tmp-written"):       true,
		filepath.Join(l.main, "written"):                                   false,
		filepath.Join(l.home, "home-written"):                              false,
		filepath.Join("/tmp", "tmp-written"):                               false,
	} {
		if _, err := os.Stat(path); (err == nil) != want {
			t.Errorf("%s exists: %v, want %v", path, err == nil, want)
		}
	}
	if data, _ := os.ReadFile(filepath.Join(l.gitFolder, "config")); string(data) != "[core]\n" {
		t.Errorf("the Git folder's config changed: %q", data)
	}
}

// The private network adds a bind after the normal plan is assembled.
// Model the resolver link on Windows Subsystem for Linux without changing the host.
func TestResolverOutsideSystemMounts(t *testing.T) {
	for _, kind := range []string{"agent", "job"} {
		t.Run(kind, func(t *testing.T) {
			l := newLayout(t)
			l.spec.ToolSocket, l.spec.SSHAuthSocket = "", ""
			var plan *Plan
			var err error
			if kind == "job" {
				plan, err = jobPlan(t.Context(), l.state, []string{l.worktree}, nil, "")
			} else {
				plan, err = NewPlan(l.spec)
			}
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			etc := filepath.Join(l.root, "etc")
			mustMkdir(t, etc)
			link := filepath.Join(etc, "resolv.conf")
			if err := os.Symlink("/mnt/wsl/resolv.conf", link); err != nil {
				t.Fatal(err)
			}
			for i := range plan.Rows {
				if plan.Rows[i].Target == "/etc" {
					plan.Rows[i] = Row{Kind: RowBind, Source: etc, Target: "/etc"}
				}
			}
			source := filepath.Join(l.root, "resolver")
			writeFile(t, source, "private resolver\n")
			plan.bind(resolvedTarget(link), source, false)
			cmd, err := BubblewrapCommand(SystemBubblewrap, plan, []string{"/bin/cat", "/etc/resolv.conf"})
			if err != nil {
				t.Fatal(err)
			}
			checkRootLast(t, cmd)
			if _, err := os.Stat(SystemBubblewrap); os.IsNotExist(err) {
				t.Skip("Bubblewrap is unavailable")
			}
			run := exec.CommandContext(t.Context(), cmd.Path, cmd.Args[1:]...)
			run.ExtraFiles = cmd.ExtraFiles
			if out, err := run.CombinedOutput(); err != nil || string(out) != "private resolver\n" {
				t.Fatalf("reading mounted resolver: %v, %s", err, out)
			}
		})
	}
}

func checkRootLast(t *testing.T, cmd Command) {
	t.Helper()
	end := slices.Index(cmd.Args, "--")
	if end < 2 || !slices.Equal(cmd.Args[end-2:end], []string{"--remount-ro", "/"}) {
		t.Error("the root must be sealed immediately before the sandbox command")
	}
	for i := 1; i < end-2; i++ {
		if cmd.Args[i] == "--remount-ro" && cmd.Args[i+1] == "/" {
			t.Error("the root was sealed before all mounts were added")
		}
	}
}

func TestJobRootLast(t *testing.T) {
	l := newLayout(t)
	cmd, err := WrapJob(SystemBubblewrap, l.state, []string{l.worktree}, nil, "", true, []string{"/bin/true"})
	if err != nil {
		t.Fatal(err)
	}
	checkRootLast(t, cmd)
}

// A probe launches the same parent-bound process as a sandboxed job.
// This substitute records the inherited affinity before doing any work.
func TestSandboxProbeUsesJobLauncher(t *testing.T) {
	program := filepath.Join(t.TempDir(), "probe")
	if err := os.WriteFile(program, []byte("#!/bin/sh\ngrep '^Cpus_allowed_list:' /proc/self/status\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var expected bytes.Buffer
	cmd := exec.Command(program)
	cmd.Stdout = &expected
	if err := workload.Start(cmd); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	got, err := runInSandbox(t.Context(), program, &Plan{Dir: "/"}, ProbeOptions{}, []string{"/unused"})
	if err != nil || !bytes.Equal(got, expected.Bytes()) {
		t.Fatalf("probe inherited %q (%v), expected job affinity %q", got, err, expected.Bytes())
	}
}
