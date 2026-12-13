package testrun

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsJobUsesPrivateHome(t *testing.T) {
	folders := partFolders{home: t.TempDir(), tmp: t.TempDir()}
	suite := &Suite{Env: map[string]string{"uSeRpRoFiLe": "outside", "TEMP": "outside", "CoDeX_HOME": "outside"}}
	env := partEnvironment([]string{"Home=outside", "lOcAlApPdAtA=outside", "Lgtm_secret=outside"}, folders, t.TempDir(), suite, "")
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
