package testrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/devenv"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWindowsJobUsesPrivateHome(t *testing.T) {
	t.Parallel()
	folders := partFolders{root: t.TempDir(), home: t.TempDir(), tmp: t.TempDir()}
	suite := &Suite{Env: map[string]string{"uSeRpRoFiLe": "outside", "TEMP": "outside", "CoDeX_HOME": "outside", "pAtH": "outside"}}
	env := partEnvironment([]string{"Home=outside", "lOcAlApPdAtA=outside", "Lgtm_secret=outside"}, folders, suite)
	if strings.Contains(strings.Join(env, "\n"), "outside") {
		t.Fatal("part inherited a private variable or a foreign home")
	}
	for _, key := range []string{"HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA"} {
		if got := envValue(env, key); got != folders.home {
			t.Fatalf("%s=%q", key, got)
		}
	}
	if hostOS() != "windows" {
		t.Fatal("Windows was reported as another operating system")
	}
	if _, err := New(Options{StateDir: t.TempDir(), OS: "linux"}); err == nil {
		t.Fatal("accepted Linux jobs on Windows")
	}
}

func TestWindowsSourceRejectsNonLocalPaths(t *testing.T) {
	t.Parallel()
	for _, name := range []string{`..\outside`, `test:stream`, `C:\outside`, "nul"} {
		source := packSource(t, map[string]string{name: "contents"})
		archive := filepath.Join(t.TempDir(), "source.tgz")
		if err := os.WriteFile(archive, source.data, 0600); err != nil {
			t.Fatal(err)
		}
		if err := unpack(archive, t.TempDir()); err == nil {
			t.Fatalf("accepted %q", name)
		}
	}
}

func TestWindowsRequiresIsolatedWorker(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	env := []string{"Path=" + dir, "HOME=" + dir}
	r, err := New(Options{StateDir: dir, SystemEnv: env})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	if len(r.ScanTools(t.Context()).GetTools()) != 0 || r.Begin(&linkv1.Command{}, 1) != linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED {
		t.Fatal("native client advertised tools or accepted a test leg")
	}
	if err := os.WriteFile(filepath.Join(dir, ".node-version"), []byte("22"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := devenv.Resolve(t.Context(), dir, env); err == nil || !strings.Contains(err.Error(), "isolated worker") {
		t.Fatalf("expected a tool isolation error, got %v", err)
	}
}
