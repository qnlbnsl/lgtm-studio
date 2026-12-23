package sandbox

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

func TestSeatbeltManagedAccountKeychain(t *testing.T) {
	t.Parallel()
	for _, managed := range []bool{false, true} {
		t.Run(fmt.Sprintf("managed=%t", managed), func(t *testing.T) {
			t.Parallel()
			l := newLayoutAt(t, seatbeltRoot(t))
			keychains := filepath.Join(l.home, "Library", "Keychains")
			fixture := filepath.Join(keychains, "fixture")
			writeFile(t, fixture, "test")
			// A project read mount would otherwise expose the fixture.
			l.spec.ReadOnlyFolders = []string{keychains}
			output := filepath.Join(l.worktree, "account-file")
			if managed {
				output = filepath.Join(l.spec.HarnessFolder, "account-file")
			} else {
				l.spec.HarnessFolder = ""
			}
			plan, err := NewPlan(l.spec)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			cmd, err := SeatbeltCommand(SandboxExec, plan, []string{"/bin/sh", "-c",
				`umask 077; echo test > "$1" || exit 2; if cat "$2" >/dev/null 2>&1; then echo visible; else echo hidden; fi`,
				"sh", output, fixture})
			if err != nil {
				t.Fatal(err)
			}
			profile := cmd.Args[2]
			for _, service := range []string{"com.apple.security.agent", "com.apple.securityd.xpc"} {
				if strings.Contains(profile, `(deny mach-lookup (global-name "`+service+`"))`) != managed {
					t.Errorf("unexpected credential service rule for %s", service)
				}
			}
			for _, service := range []string{"com.apple.SecurityServer", "com.apple.trustd"} {
				if strings.Contains(profile, `(deny mach-lookup (global-name "`+service+`"))`) {
					t.Errorf("denied certificate trust service %s", service)
				}
			}
			proc := exec.Command(cmd.Path, cmd.Args[1:]...)
			proc.Dir = l.worktree
			got, err := proc.CombinedOutput()
			if err != nil {
				t.Fatalf("sandbox command: %v: %s", err, got)
			}
			want := "visible"
			if managed {
				want = "hidden"
			}
			if strings.TrimSpace(string(got)) != want {
				t.Errorf("credential store fixture: got %q, want %q", got, want)
			}
		})
	}
}

func TestSeatbeltInteractiveKeepsGitSettings(t *testing.T) {
	t.Parallel()
	for _, signed := range []bool{false, true} {
		t.Run(fmt.Sprintf("signed=%t", signed), func(t *testing.T) {
			t.Parallel()
			l := newLayout(t)
			l.spec.HookSocket = filepath.Join(l.root, "run", "h.sock")
			plan, err := NewPlan(l.spec)
			if err != nil {
				t.Fatal(err)
			}
			defer plan.Close()
			command, err := SeatbeltCommand(SandboxExec, plan, []string{"/usr/bin/git", "config", "--list"})
			if err != nil {
				t.Fatal(err)
			}
			// The runner merges the launch's settings, the plan's settings, and the signing
			// key in that order. Execute only env and Git to check the resulting settings.
			settings := []gitenv.Setting{{Key: "core.editor", Value: "vi"}, {Key: "credential.helper", Value: "osxkeychain"}}
			settings = append(settings, gitenv.Settings(plan.Env)...)
			if signed {
				settings = append(settings, signing.KeySettings("/machine-signing-key")...)
			}
			cmd := exec.Command(command.Args[3], command.Args[4:]...)
			cmd.Env = gitenv.AppendConfig(append([]string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"},
				gitenv.WithoutConfig(plan.Env)...), settings...)
			cmd.Dir = plan.TempFolder
			output, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("Git did not read the interactive environment: %v\n%s", err, output)
			}
			text := string(output)
			for _, want := range []string{"core.editor=vi\n", "credential.helper=osxkeychain\n", "credential.helper=\n"} {
				if !strings.Contains(text, want) {
					t.Errorf("Git settings lack %q:\n%s", want, text)
				}
			}
			if signed {
				for _, want := range []string{"gpg.format=ssh\n", "user.signingkey=/machine-signing-key\n", "commit.gpgsign=true\n", "tag.gpgsign=true\n"} {
					if !strings.Contains(text, want) {
						t.Errorf("Git lost a signing setting %q:\n%s", want, text)
					}
				}
			}
		})
	}
}

// TestSeatbeltProfile checks the text of the profile and the command line of sandbox-exec (rules 42
// to 47 and 58): it allows by default, restricts file access and outbound connections, and applies
// later rules over earlier ones.
func TestSeatbeltProfile(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	l.spec.RelaySocket = filepath.Join(l.root, "run", "usage.sock")
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	cmd, err := SeatbeltCommand(SandboxExec, plan, []string{"/adapter", "--flag"})
	if err != nil {
		t.Fatalf("SeatbeltCommand: %v", err)
	}
	if cmd.Path != "/usr/bin/sandbox-exec" || len(cmd.Args) < 3 || cmd.Args[0] != cmd.Path || cmd.Args[1] != "-p" {
		t.Fatalf("command %q %q, want /usr/bin/sandbox-exec -p <profile>", cmd.Path, cmd.Args)
	}
	if len(cmd.ExtraFiles) != 0 {
		t.Errorf("Seatbelt passes no descriptors, got %d", len(cmd.ExtraFiles))
	}
	profile := cmd.Args[2]
	rest := cmd.Args[3:]
	agentHome, tempFolder := HomeFolder(l.state, l.spec.AgentID), TempFolder(l.state, "start-1")
	// Rules 42 and 43: HOME names the agent home and TMPDIR the start's folder.
	want := []string{"/usr/bin/env", "HOME=" + agentHome, "TMPDIR=" + tempFolder, "TMP=" + tempFolder,
		"TEMP=" + tempFolder, "/adapter", "--flag"}
	if !slices.Equal(rest, want) {
		t.Errorf("command after the profile = %q, want %q", rest, want)
	}

	// Rule 47: every path is a literal after its links were resolved. The temporary folder of macOS
	// lies under /var, which is a link to /private/var.
	r := func(path string) string { return resolvePath(path) }
	if strings.Contains(profile, `"/var/`) || strings.Contains(profile, `"/tmp"`) || strings.Contains(profile, `"/tmp/`) {
		t.Errorf("the profile names a path through a link:\n%s", profile)
	}
	q := func(path string) string { return `"` + r(path) + `"` }
	at := func(part string) int {
		t.Helper()
		i := strings.Index(profile, part)
		if i < 0 {
			t.Errorf("the profile lacks %s", part)
		}
		return i
	}
	header := at("(version 1)")
	allowDefault := at("(allow default)")
	denyHome := at("(deny file-read* (subpath " + q(l.home) + "))")
	denyWrite := at("(deny file-write*)")
	if !(header == 0 && header < allowDefault && allowDefault < denyHome && denyHome < denyWrite) {
		t.Errorf("the profile does not begin with the allow, then the denies:\n%s", profile)
	}
	// Rule 43: the shared temporary folders stay writable.
	at("(allow file-write* (subpath \"/private/tmp\"))")
	// The agent's folder, the start's temporary folder, the agent home and the harness folders are
	// writable at their host paths.
	for _, path := range []string{l.worktree, tempFolder, agentHome, l.spec.HarnessFolder, l.spec.CodexSessionFolder,
		l.gitFolder, l.spec.ToolSocket, l.spec.SSHAuthSocket} {
		if at("(allow file-write* (subpath "+q(path)+"))") < denyWrite {
			t.Errorf("the write of %s is allowed before every write is denied", path)
		}
		at("(allow file-read* (subpath " + q(path) + "))")
	}
	// Rows that the sandbox shows read-only: readable, and denied writing after the write deny.
	for _, path := range []string{filepath.Join(l.home, ".ssh", "known_hosts"), filepath.Join(l.home, ".local", "bin"),
		filepath.Join(l.home, ".cargo"), l.spec.Members[0], l.spec.ClientProgram} {
		at("(allow file-read* (subpath " + q(path) + "))")
		at("(deny file-write* (subpath " + q(path) + "))")
	}
	// Rule 44: the Git folder's config and hooks are denied writing after the Git folder is allowed.
	gitAllow := at("(allow file-write* (subpath " + q(l.gitFolder) + "))")
	for _, name := range []string{"config", "hooks"} {
		if deny := at("(deny file-write* (subpath " + q(filepath.Join(l.gitFolder, name)) + "))"); deny < gitAllow {
			t.Errorf("the deny of %s comes before the Git folder is allowed", name)
		}
	}
	// Rule 42: the client writes .gitconfig into the agent home, and the profile denies writing it.
	gitconfig := filepath.Join(agentHome, ".gitconfig")
	if data, err := os.ReadFile(gitconfig); err != nil || string(data) != "[user]\n" {
		t.Errorf(".gitconfig in the agent home = %q, %v; want the Git settings file", data, err)
	}
	if deny := at("(deny file-write* (literal " + q(gitconfig) + "))"); deny < at("(allow file-write* (subpath "+q(agentHome)+"))") {
		t.Errorf("the deny of .gitconfig comes before the agent home is allowed")
	}
	// The rest of the owner's home and of the state folder is hidden: no row allows it.
	for _, path := range []string{filepath.Join(l.home, ".ssh"), filepath.Join(l.home, ".claude"), l.main, l.state} {
		if strings.Contains(profile, "(allow file-read* (subpath "+q(path)+"))") {
			t.Errorf("the profile shows %s", path)
		}
	}
	// The folders on the way to an allowed path show their metadata only, so that a lookup of the
	// real path of the agent's folder works.
	at("(allow file-read-metadata (literal " + q(l.home) + "))")
	at("(allow file-read-metadata (literal " + q(filepath.Join(l.home, "lgtm", "repositories")) + "))")
	// Rule 45: a signal reaches only a process of the same sandbox.
	if deny, allow := at("(deny signal)"), at("(allow signal (target same-sandbox))"); allow < deny {
		t.Errorf("the signal allow comes before its deny")
	}
	// Rule 58: outbound connections are allowed by default except to loopback and local sockets.
	loopbackDeny := at(`(deny network-outbound (remote ip "localhost:*"))`)
	socketDeny := at(`(deny network-outbound (remote unix-socket (subpath "/")))`)
	if allowDefault >= loopbackDeny || allowDefault >= socketDeny {
		t.Error("the outbound denies must come after the default allow")
	}
	for _, path := range []string{l.spec.ToolSocket, l.spec.RelaySocket, l.spec.SSHAuthSocket, "/private/var/run/mDNSResponder"} {
		if allow := at("(allow network-outbound (remote unix-socket (subpath " + q(path) + ")))"); allow <= socketDeny {
			t.Errorf("the socket exception for %s must come after the socket deny", path)
		}
	}
	for line := range strings.SplitSeq(profile, "\n") {
		if strings.HasPrefix(line, "(deny network") && line != `(deny network-outbound (remote ip "localhost:*"))` &&
			line != `(deny network-outbound (remote unix-socket (subpath "/")))` {
			t.Errorf("the profile denies another part of the network: %s", line)
		}
		if strings.HasPrefix(line, "(allow network") &&
			(!strings.HasPrefix(line, `(allow network-outbound (remote unix-socket (subpath "`) ||
				line == `(allow network-outbound (remote unix-socket (subpath "/")))`) {
			t.Errorf("the profile allows more than the designated local sockets: %s", line)
		}
	}
}

// TestSeatbeltRefusesAPathItCannotName: a path with a control character cannot be named as a
// literal of the profile, and the command is refused instead of a profile that names another path.
func TestSeatbeltRefusesAPathItCannotName(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	bad := filepath.Join(l.root, "run", "bad\nname")
	writeFile(t, bad, "x")
	l.spec.Members = append(l.spec.Members, bad)
	plan, err := NewPlan(l.spec)
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()
	if _, err := SeatbeltCommand(SandboxExec, plan, []string{"/adapter"}); err == nil {
		t.Errorf("SeatbeltCommand accepted a path with a line break")
	}
}

// seatbeltRoot returns a folder for a machine that the sandbox runs on. It lies in the owner's home
// folder, because the temporary folders of macOS stay writable inside the sandbox (rule 43), so a
// layout there could not show a refused write.
func seatbeltRoot(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat(SandboxExec); err != nil {
		t.Skip("no sandbox-exec on this machine")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home folder")
	}
	root, err := os.MkdirTemp(home, ".lgtm-seatbelt-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// TestSeatbeltConfinesAShell runs a shell under the real Seatbelt and checks what it can read, write
// and signal.
func TestSeatbeltConfinesAShell(t *testing.T) {
	t.Parallel()
	root := seatbeltRoot(t)
	home := filepath.Join(root, "home")
	state := filepath.Join(home, ".local", "state", "lgtm-runner")
	main := filepath.Join(home, "lgtm", "repositories", "app")
	worktree := filepath.Join(home, "lgtm", "repositories", "worktrees", "agent-1")
	git := filepath.Join(main, ".git")
	for _, dir := range []string{state, filepath.Join(git, "hooks"), filepath.Join(git, "worktrees", "agent-1"), worktree} {
		mustMkdir(t, dir)
	}
	writeFile(t, filepath.Join(git, "config"), "[core]\n")
	writeFile(t, filepath.Join(git, "worktrees", "agent-1", "commondir"), "../..\n")
	writeFile(t, filepath.Join(worktree, ".git"), "gitdir: "+filepath.Join(git, "worktrees", "agent-1")+"\n")
	writeFile(t, filepath.Join(home, ".ssh", "known_hosts"), "host key\n")
	writeFile(t, filepath.Join(home, ".ssh", "id_test"), "private\n")
	writeFile(t, filepath.Join(state, "key"), "machine key\n")
	writeFile(t, GitConfigFile(state), "[user]\n\tname = Owner\n")
	plan, err := NewPlan(Spec{StateFolder: state, Home: home, StartID: "start-1", AgentFolder: worktree, GitFolder: git,
		SearchPath: "/usr/bin:/bin"})
	if err != nil {
		t.Fatalf("NewPlan: %v", err)
	}
	defer plan.Close()

	checks := []struct {
		name, command string
		works         bool
	}{
		{"read a private key", fmt.Sprintf("cat '%s/.ssh/id_test'", home), false},
		{"list the home folder", fmt.Sprintf("ls '%s'", home), false},
		{"read the machine key", fmt.Sprintf("cat '%s/key'", state), false},
		{"read known_hosts", fmt.Sprintf("cat '%s/.ssh/known_hosts'", home), true},
		{"write the agent's folder", fmt.Sprintf("echo x > '%s/file'", worktree), true},
		{"write the main checkout", fmt.Sprintf("echo x > '%s/file'", main), false},
		{"write the home folder", fmt.Sprintf("echo x > '%s/file'", home), false},
		{"write the Git folder", fmt.Sprintf("echo x > '%s/probe-object'", git), true},
		{"write the Git config", fmt.Sprintf("echo x >> '%s/config'", git), false},
		{"write a hook", fmt.Sprintf("echo x > '%s/hooks/pre-commit'", git), false},
		{"write the temporary folder", `echo x > "$TMPDIR/file"`, true},
		{"write the agent home", `echo x > "$HOME/file"`, true},
		{"read the Git settings", `grep -q 'name = Owner' "$HOME/.gitconfig"`, true},
		{"write the Git settings", `echo x >> "$HOME/.gitconfig"`, false},
		{"signal a process outside", `kill -CONT "$PPID"`, false},
		{"signal an own process", `sleep 30 & kill "$!"`, true},
	}
	var script strings.Builder
	for i, check := range checks {
		fmt.Fprintf(&script, "if ( %s ) >/dev/null 2>&1; then echo %d yes; else echo %d no; fi\n", check.command, i, i)
	}
	script.WriteString(`echo "home=$HOME"; echo "tmpdir=$TMPDIR"` + "\n")
	cmd, err := SeatbeltCommand(SandboxExec, plan, []string{"/bin/sh", "-c", script.String()})
	if err != nil {
		t.Fatalf("SeatbeltCommand: %v", err)
	}
	run := exec.Command(cmd.Path, cmd.Args[1:]...)
	run.Dir = plan.Dir
	run.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home}
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("the sandbox failed: %v\n%s", err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for i, check := range checks {
		want := fmt.Sprintf("%d %s", i, map[bool]string{true: "yes", false: "no"}[check.works])
		if !slices.Contains(lines, want) {
			t.Errorf("%s: works = %v wanted, output:\n%s", check.name, check.works, out)
		}
	}
	for _, line := range []string{"home=" + plan.HomeFolder, "tmpdir=" + TempFolder(state, "start-1")} {
		if !slices.Contains(lines, line) {
			t.Errorf("output lacks %q:\n%s", line, out)
		}
	}
	for _, path := range []string{filepath.Join(main, "file"), filepath.Join(home, "file")} {
		if _, err := os.Lstat(path); err == nil {
			t.Errorf("a refused write reached %s", path)
		}
	}
}

// seatbeltProbeOptions is a machine for the probe whose home lies outside the writable temporary
// folders of macOS.
func seatbeltProbeOptions(t *testing.T) ProbeOptions {
	t.Helper()
	home := filepath.Join(seatbeltRoot(t), "home")
	state := filepath.Join(home, ".local", "state", "lgtm-runner")
	mustMkdir(t, state)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return ProbeOptions{StateFolder: state, Home: home, ClientProgram: self, SearchPath: "/usr/bin:/bin"}
}

// TestSeatbeltProbeWorks runs the probe under the real Seatbelt: the checks pass, the kind is
// Seatbelt without a version, and nothing is left.
func TestSeatbeltProbeWorks(t *testing.T) {
	t.Parallel()
	opts := seatbeltProbeOptions(t)
	result := Probe(context.Background(), opts)
	if result.State != StateWorks || result.Kind != KindSeatbelt || result.Version != "" || result.Program != SandboxExec {
		t.Fatalf("Probe = %+v, want Works with Seatbelt and no version", result)
	}
	if proto := result.Proto(); proto == nil || proto.Version != nil {
		t.Errorf("Proto = %v, want Seatbelt without a version", proto)
	}
	if left := leftovers(t, opts); len(left) != 0 {
		t.Errorf("the probe left %v", left)
	}
}

// TestSeatbeltProbeRefusesAProgramThatDoesNotConfine: a sandbox-exec that runs the command without
// a profile fails the checks, and the state is Refused. A machine without the program is Missing.
func TestSeatbeltProbeRefusesAProgramThatDoesNotConfine(t *testing.T) {
	// Serial. This case changes the shared seatbeltProgram setting.
	opts := seatbeltProbeOptions(t)
	saved := seatbeltProgram
	t.Cleanup(func() { seatbeltProgram = saved })

	seatbeltProgram = fakeProgram(t, `shift 2; exec "$@"`)
	if result := Probe(context.Background(), opts); result.State != StateRefused || result.Kind != KindSeatbelt {
		t.Errorf("Probe with an unconfined program = %+v, want Refused", result)
	}
	if left := leftovers(t, opts); len(left) != 0 {
		t.Errorf("the refused probe left %v", left)
	}

	seatbeltProgram = filepath.Join(t.TempDir(), "no-sandbox-exec")
	if result := Probe(context.Background(), opts); result.State != StateMissing || result.Kind != KindSeatbelt {
		t.Errorf("Probe without a program = %+v, want Missing", result)
	}
}
