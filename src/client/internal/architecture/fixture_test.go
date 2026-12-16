package architecture

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
)

// The marker of the environment file of the fixture. A scan that opened the file would have to
// hold it somewhere, and no result may.
const privateMarker = "hunter2-never-in-a-scan"

// gitIn runs Git in a folder of a test with a fixed identity and without the user's settings.
func gitIn(t testing.TB, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main", "-c", "core.autocrlf=false"}, args...)
	cmd := exec.Command("git", full...)
	cmd.Dir = dir
	cmd.Env = append(testgit.Env(), "GIT_AUTHOR_DATE=2026-12-15T10:00:00Z", "GIT_COMMITTER_DATE=2026-12-15T10:00:00Z")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func writeFile(t testing.TB, root, name, content string) {
	t.Helper()
	target := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// shopFixture copies the fixture application into a temporary folder and commits it there. It
// adds the files that the repository of this test cannot hold itself: an ignore file, private
// files, a picture, a file with binary content, symbolic links, an ignored file and an untracked
// file.
func shopFixture(t testing.TB) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "shop")
	source := filepath.Join("testdata", "shop")
	err = filepath.WalkDir(source, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(source, name)
		target := filepath.Join(root, relative)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		content, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, root, ".gitignore", "build/\n*.log\n")
	// The environment file holds Go code. A scan that read it would find a program in it.
	writeFile(t, root, ".env", "SHOP_DATABASE=postgres://shop:"+privateMarker+"@db.shop.dev/shop\npackage main\nfunc main() {}\n")
	writeFile(t, root, "deploy/tls/server.pem", "-----BEGIN PRIVATE KEY-----\n"+privateMarker+"\n-----END PRIVATE KEY-----\n")
	writeFile(t, root, "web/public/logo.png", "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	writeFile(t, root, "web/src/lib/blob.js", "export const blob = '\x00\x01\x02';\n")
	if err := os.Symlink("architecture.md", filepath.Join(root, "docs", "latest.md")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "outside.go")
	if err := os.WriteFile(outside, []byte("package outside\n\nfunc OutsideTheCheckout() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The link names its target by a relative path, so that every copy of the fixture has the same commit.
	if err := os.Symlink("../../../outside.go", filepath.Join(root, "internal", "api", "linked.go")); err != nil {
		t.Fatal(err)
	}
	gitIn(t, root, "init", "-q", "-b", "main")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "commit", "-q", "-m", "The shop")
	writeFile(t, root, "build/ignored.go", "package ignored\n\nfunc IgnoredByGit() {}\n")
	writeFile(t, root, "debug.log", "ignored\n")
	writeFile(t, root, "untracked.go", "package main\n\nfunc UntrackedFile() {}\n")
	return root
}

// openLog records the files that a scan opens.
type openLog struct {
	mu     sync.Mutex
	opened map[string]int
}

func (l *openLog) open(root *os.Root, name string) (*os.File, error) {
	l.mu.Lock()
	if l.opened == nil {
		l.opened = map[string]int{}
	}
	l.opened[name]++
	l.mu.Unlock()
	return root.Open(name)
}

func (l *openLog) count(name string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.opened[name]
}

func (l *openLog) total() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := 0
	for _, count := range l.opened {
		total += count
	}
	return total
}

func (l *openLog) reset() {
	l.mu.Lock()
	l.opened = nil
	l.mu.Unlock()
}

func scanFixture(t testing.TB, root string, opts Options) *linkv1.ArchitectureScan {
	t.Helper()
	scan, err := Scan(t.Context(), root, opts)
	if err != nil {
		t.Fatalf("scan: %v", err)
	}
	return scan
}

func fileOf(scan *linkv1.ArchitectureScan, name string) *linkv1.ArchitectureScanFile {
	for _, file := range scan.GetFiles() {
		if file.GetPath() == name {
			return file
		}
	}
	return nil
}

func endpointOf(scan *linkv1.ArchitectureScan, id string) *linkv1.ArchitectureScanEndpoint {
	for _, endpoint := range scan.GetEndpoints() {
		if endpoint.GetId() == id {
			return endpoint
		}
	}
	return nil
}

func storeOf(scan *linkv1.ArchitectureScan, id string) *linkv1.ArchitectureScanStore {
	for _, store := range scan.GetStores() {
		if store.GetId() == id {
			return store
		}
	}
	return nil
}

func externalOf(scan *linkv1.ArchitectureScan, id string) *linkv1.ArchitectureScanExternal {
	for _, external := range scan.GetExternals() {
		if external.GetId() == id {
			return external
		}
	}
	return nil
}

func processOf(scan *linkv1.ArchitectureScan, id string) *linkv1.ArchitectureScanProcess {
	for _, process := range scan.GetProcesses() {
		if process.GetId() == id {
			return process
		}
	}
	return nil
}
