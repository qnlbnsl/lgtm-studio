package sandbox

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// testNode returns the Node.js that npm comes with, with the folder of its program, or skips the test.
func testNode(t *testing.T) (node, folder string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("The test needs Node.js.")
	}
	if node, err = filepath.EvalSymlinks(node); err != nil {
		t.Fatal(err)
	}
	folder = filepath.Dir(node)
	if !exists(filepath.Join(folder, "npm")) {
		t.Skip("The test needs the npm beside Node.js.")
	}
	return node, folder
}

func fixtureGit(t *testing.T, home, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)
	cmd := exec.CommandContext(t.Context(), "/usr/bin/git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Git %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

// A builder of an import installs the locked packages in its own worktree and runs the check of its
// task there (issue 2715). The packages come from a registry, no install script runs, the worktree
// stays clean, and neither the main checkout nor the worktree of another builder changes.
func TestBuilderInstallsPackagesInItsOwnWorktree(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	program := testBubblewrap(t)
	_, nodeFolder := testNode(t)
	root := t.TempDir()
	home := filepath.Join(root, "home")
	state := filepath.Join(home, "state")
	main := filepath.Join(root, "external", "checkout")

	var archive bytes.Buffer
	zip := gzip.NewWriter(&archive)
	files := tar.NewWriter(zip)
	for name, text := range map[string]string{
		"package/package.json": `{"name":"checker","version":"1.0.0","bin":{"checker":"checker.js"},"scripts":{"install":"touch install-script-ran"}}`,
		"package/checker.js":   "#!/usr/bin/env node\nconsole.log('checked ' + require('fs').readFileSync('source.txt', 'utf8').trim())\n",
	} {
		if err := files.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(text)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := files.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := files.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zip.Close(); err != nil {
		t.Fatal(err)
	}
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(archive.Bytes()) }))
	defer registry.Close()
	sum := sha512.Sum512(archive.Bytes())

	writeFile(t, filepath.Join(main, "source.txt"), "the main checkout\n")
	writeFile(t, filepath.Join(main, ".gitignore"), "node_modules/\n")
	writeFile(t, filepath.Join(main, "package.json"), `{"name":"product","version":"1.0.0","dependencies":{"checker":"1.0.0"}}`)
	writeFile(t, filepath.Join(main, "package-lock.json"), fmt.Sprintf(`{"name":"product","version":"1.0.0","lockfileVersion":3,"requires":true,"packages":{
"":{"name":"product","version":"1.0.0","dependencies":{"checker":"1.0.0"}},
"node_modules/checker":{"version":"1.0.0","resolved":"%s/checker-1.0.0.tgz","integrity":"sha512-%s","hasInstallScript":true,"bin":{"checker":"checker.js"}}}}`,
		registry.URL, base64.StdEncoding.EncodeToString(sum[:])))
	writeFile(t, GitConfigFile(state), "[user]\n\tname = Fixture\n\temail = fixture@example.invalid\n")
	fixtureGit(t, home, main, "init", "--initial-branch=main")
	fixtureGit(t, home, main, "add", ".")
	fixtureGit(t, home, main, "commit", "-m", "Fixture")
	builder, sibling := filepath.Join(state, "worktrees", "builder"), filepath.Join(state, "worktrees", "sibling")
	fixtureGit(t, home, main, "worktree", "add", "--lock", "-b", "builder", builder)
	fixtureGit(t, home, main, "worktree", "add", "--lock", "-b", "sibling", sibling)

	plan, err := NewPlan(Spec{
		Home: home, StateFolder: state, StartID: "builder-checks", AgentID: "builder", AgentFolder: builder,
		GitFolder: filepath.Join(main, ".git"), ToolFolders: []string{filepath.Dir(nodeFolder)},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	command, err := wrapCommand(program, plan, []string{"/bin/sh", "-c", `set -eu
echo 'the work of the builder' > source.txt
npm ci --ignore-scripts --no-audit --no-fund --workspaces=false
npm exec --offline -- checker
git add source.txt
git commit -q -m 'The builder checked its work.'
test -z "$(git status --porcelain)"`})
	if err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), command.Path, command.Args[1:]...)
	run.ExtraFiles = command.ExtraFiles
	run.Env = append([]string{"PATH=" + nodeFolder + ":/usr/bin:/bin", "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1"}, plan.Env...)
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("The builder could not run its check: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "checked the work of the builder\n") {
		t.Errorf("The check did not read the builder's own file:\n%s", out)
	}
	if exists(filepath.Join(builder, "node_modules", "checker", "install-script-ran")) {
		t.Error("The installation ran an install script.")
	}
	for _, other := range []string{main, sibling} {
		if exists(filepath.Join(other, "node_modules")) || fixtureGit(t, home, other, "status", "--porcelain") != "" {
			t.Errorf("The installation changed %s.", other)
		}
	}
}

// The sandbox of Codex refuses the system calls of a network, and shutdown(2) is one of them. The
// privacy check must run there, because AGENTS.md asks it of every agent (issue 2716).
func TestPrivacyCheckRunsWithoutShutdown(t *testing.T) {
	// Serial. Bubblewrap discovery reads the account's shared adapter cache.
	program := testBubblewrap(t)
	node, _ := testNode(t)
	script, err := filepath.Abs("../../../../scripts/check-private.mjs")
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	main, worktree := filepath.Join(home, "main"), filepath.Join(home, "worktree")
	writeFile(t, filepath.Join(main, "clean.txt"), "Nothing private.\n")
	fixtureGit(t, home, main, "init", "--initial-branch=main")
	fixtureGit(t, home, main, "add", ".")
	fixtureGit(t, home, main, "commit", "-m", "Fixture")
	fixtureGit(t, home, main, "worktree", "add", "-b", "reviewer", worktree)

	// Load the number of the system call, and answer shutdown with EPERM and any other with success.
	var filter bytes.Buffer
	for _, step := range []struct {
		code    uint16
		yes, no uint8
		value   uint32
	}{
		{0x20, 0, 0, 0},
		{0x15, 0, 1, syscall.SYS_SHUTDOWN},
		{0x06, 0, 0, 0x00050000 | uint32(syscall.EPERM)},
		{0x06, 0, 0, 0x7fff0000},
	} {
		if err := binary.Write(&filter, binary.NativeEndian, step); err != nil {
			t.Fatal(err)
		}
	}
	filterFile := filepath.Join(home, "filter")
	writeFile(t, filterFile, filter.String())
	check := func(args ...string) (string, error) {
		file, err := os.Open(filterFile)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		cmd := exec.CommandContext(t.Context(), program, append([]string{"--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-pid", "--seccomp", "3", "--", node}, args...)...)
		cmd.ExtraFiles = []*os.File{file}
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// The filter refuses what Codex refuses: a child with a pipe for its input.
	if out, err := check("-e", `const r = require("child_process").spawnSync("true"); process.exit(r.error?.code === "EPERM" ? 0 : 1)`); err != nil {
		t.Fatalf("The filter does not refuse shutdown: %v\n%s", err, out)
	}
	if out, err := check(script, worktree); err != nil {
		t.Errorf("The privacy check failed on a clean read-only worktree: %v\n%s", err, out)
	}
	writeFile(t, filepath.Join(worktree, "clean.txt"), "See /home/"+"realname/notes.\n")
	if out, err := check(script, worktree); err == nil || !strings.Contains(out, "clean.txt:1: home-path") {
		t.Errorf("The privacy check missed a private path: %v\n%s", err, out)
	}
}
