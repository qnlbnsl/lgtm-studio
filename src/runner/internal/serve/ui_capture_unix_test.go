//go:build !windows

package serve

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A check that runs out of time leaves no browser and no profile behind, although Playwright starts
// Chromium in a process group of its own. The browser here is a script that never answers.
func TestUICheckEndsAHangingBrowser(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is unavailable")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(deps, "@playwright", "test")); err != nil {
		t.Skip("Playwright is unavailable")
	}
	for name, busy := range map[string]bool{"Node answers": false, "Node hangs too": true} {
		t.Run(name, func(t *testing.T) {
			modules, temp, browsers := deps, t.TempDir(), t.TempDir()
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", browsers)
			t.Setenv("TMP", temp)
			if busy {
				// The same Playwright, in a Node that stops answering once the browser runs.
				modules = t.TempDir()
				dir := filepath.Join(modules, "@playwright", "test")
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				for file, text := range map[string]string{
					"package.json": `{"version":"1.64.1"}`,
					"index.js": `const real = require(` + strconv.Quote(filepath.Join(deps, "@playwright", "test")) + `).chromium;
const fs = require('fs');
exports.chromium = { executablePath: () => real.executablePath(), launch: options => {
	real.launch(options).catch(() => {});
	setInterval(() => { if (fs.existsSync(` + strconv.Quote(filepath.Join(browsers, "pid")) + `)) for (;;); }, 10);
	return new Promise(() => {});
} };`} {
					if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Setenv("LGTM_UI_NODE_MODULES", modules)
			ask := exec.CommandContext(t.Context(), node, "-p", `require(process.argv[1]).chromium.executablePath()`, filepath.Join(deps, "@playwright", "test"))
			out, err := ask.Output()
			browser := strings.TrimSpace(string(out))
			if err != nil || !strings.HasPrefix(browser, browsers) {
				t.Fatalf("Playwright names the browser %q: %v", browser, err)
			}
			script := "#!/bin/sh\necho $$ >" + filepath.Join(browsers, "new") + "\nmv " + filepath.Join(browsers, "new") + " " +
				filepath.Join(browsers, "pid") + "\nsleep 300 &\nwait\n"
			if err := os.MkdirAll(filepath.Dir(browser), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(browser, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := CheckUIRuntime(t.Context()); err != ErrUIBusy {
				t.Errorf("the check returned %v, want %v", err, ErrUIBusy)
			}
			text, err := os.ReadFile(filepath.Join(browsers, "pid"))
			if err != nil {
				t.Fatal("the browser did not start")
			}
			group, err := strconv.Atoi(strings.TrimSpace(string(text)))
			if err != nil || group <= 1 {
				t.Fatalf("the browser wrote the process %q", text)
			}
			t.Cleanup(func() { _ = syscall.Kill(-group, syscall.SIGKILL) })
			for deadline := time.Now().Add(5 * time.Second); syscall.Kill(-group, 0) == nil; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the browser still runs after the check")
				}
			}
			left, err := filepath.Glob(filepath.Join(temp, "playwright*"))
			if err != nil || !busy && len(left) != 0 {
				t.Errorf("the check left the profiles %v: %v", left, err)
			}
		})
	}
}
