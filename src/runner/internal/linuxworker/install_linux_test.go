package linuxworker

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// Exercise the embedded transaction in a synthetic bin directory under the
// test user. Only the WSL account launch and process inventory are simulated.
func TestGuestUpgradeTransaction(t *testing.T) {
	t.Parallel()
	const fixture = `
import os, signal, sys
scope = {"__name__": "fixture"}
exec(sys.argv[1], scope)
directory, scenario, count, digest = sys.argv[2:]
current = os.path.join(directory, "lgtm-runner")
real_listdir = os.listdir
processes = ["52"] if scenario in ("busy", "consent", "still-busy", "stop-failed", "bad-stage") else []
os.listdir = lambda path: processes if path == "/proc" else real_listdir(path)
os.readlink = lambda path: current
real_sync = os.fsync
def sync(fd):
    if scenario == "flush" and os.path.samefile(fd, directory) and any(p.endswith(".previous") for p in os.listdir(directory)):
        os.fsync = real_sync
        raise OSError("backup flush failed")
    real_sync(fd)
os.fsync = sync

real_replace = os.replace
def replace(src, dst):
    if src.endswith(".previous"):
        if scenario == "during-rollback":
            os.kill(os.getpid(), signal.SIGTERM)
        return real_replace(src, dst)
    if scenario == "before-rename":
        os.kill(os.getpid(), signal.SIGTERM)
    real_replace(src, dst)
    if scenario in ("after-rename", "during-rollback"):
        os.kill(os.getpid(), signal.SIGHUP)
os.replace = replace

real_unlink = os.unlink
def unlink(path):
    if scenario == "during-commit" and path.endswith(".previous"):
        os.kill(os.getpid(), signal.SIGHUP)
    real_unlink(path)
os.unlink = unlink

def invoke(path, *args):
    with open(path) as stream:
        version = stream.read()
    if args == ("version",):
        return version
    if path != current or args[:2] != ("linux-worker-guest", version):
        raise RuntimeError("unexpected command")
    if args[2] == "end-agents":
        open(os.path.join(directory, "..", "ended-" + version), "x").close()
        if scenario == "stop-failed":
            raise RuntimeError("stop failed")
        if scenario != "still-busy":
            processes.clear()
        return ""
    if args[2] == "check":
        if scenario == "during-check":
            os.kill(os.getpid(), signal.SIGTERM)
        if scenario == "isolation":
            raise RuntimeError("isolation check failed")
        open(os.path.join(directory, "checked"), "x").close()
        return ""
    if args[2] != "status":
        raise RuntimeError("unexpected role")
    if scenario == "locked" and version == "1.2.3":
        raise RuntimeError("state locked")
    if scenario == "identity" and version == "1.2.4":
        return '{"state":"ready","enrolled":false}'
    with open(os.path.join(directory, "..", "home", "identity.json")) as stream:
        return stream.read()

consent = scenario in ("consent", "still-busy", "stop-failed", "bad-stage", "already-idle")
scope["install"](directory, "1.2.3", "1.2.4", int(count), digest, invoke, consent)
`
	for _, scenario := range []string{"success", "unenrolled", "busy", "locked", "corruption", "truncated", "extra", "wrong-version", "identity", "isolation", "symlink", "writable",
		"consent", "still-busy", "stop-failed", "bad-stage", "already-idle", "flush", "before-rename", "after-rename", "during-check", "during-rollback", "during-commit"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			userHome := filepath.Join(root, "home")
			for _, dir := range []string{bin, userHome} {
				if err := os.Mkdir(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			state := `{"state":"ready","enrolled":true,"machineId":"stable","address":"https://example.invalid"}`
			if scenario == "unenrolled" {
				state = `{"state":"ready","enrolled":false}`
			}
			files := map[string]string{"identity.json": state, "repository.txt": "work in progress", "key": "synthetic secret"}
			for name, value := range files {
				if err := os.WriteFile(filepath.Join(userHome, name), []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join(bin, "lgtm-runner")
			if scenario == "symlink" {
				if err := os.Symlink(filepath.Join(userHome, "repository.txt"), path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte("1.2.3"), 0755); err != nil {
				t.Fatal(err)
			}
			if scenario == "writable" {
				if err := os.Chmod(path, 0777); err != nil {
					t.Fatal(err)
				}
			}
			data := []byte("1.2.4")
			if scenario == "wrong-version" || scenario == "bad-stage" {
				data = []byte("1.2.5")
			}
			count := strconv.Itoa(len(data))
			digest := fmt.Sprintf("%x", sha256.Sum256(data))
			switch scenario {
			case "corruption":
				data[0] = '0'
			case "truncated":
				data = data[:3]
			case "extra":
				data = append(data, 0)
			}
			cmd := exec.CommandContext(t.Context(), "/usr/bin/python3", "-I", "-S", "-c", fixture, installer, bin, scenario, count, digest)
			cmd.Stdin = bytes.NewReader(data)
			raw, err := cmd.CombinedOutput()
			success := scenario == "success" || scenario == "unenrolled" || scenario == "consent" || scenario == "already-idle" || scenario == "during-commit"
			if (err == nil) != success {
				t.Fatalf("upgrade result %v %s", err, raw)
			}
			wantEnd := scenario == "consent" || scenario == "still-busy" || scenario == "stop-failed"
			if _, err := os.Stat(filepath.Join(root, "ended-1.2.3")); (err == nil) != wantEnd {
				t.Fatalf("unexpected end-agents call %v %s", err, raw)
			}
			var exit *exec.ExitError
			busy := errors.As(err, &exit) && exit.ExitCode() == 75 && string(raw) == "worker-busy\n"
			if busy != (scenario == "busy" || scenario == "still-busy") {
				t.Fatalf("unexpected busy result %v %s", err, raw)
			}
			if (scenario == "before-rename" || scenario == "after-rename" || scenario == "during-check" || scenario == "during-rollback") && !bytes.Contains(raw, []byte("InterruptedError")) {
				t.Fatalf("did not handle signal %v %s", err, raw)
			}
			expected := "1.2.3"
			if success {
				expected = "1.2.4"
			} else if scenario == "symlink" {
				expected = files["repository.txt"]
			}
			if content, err := os.ReadFile(path); err != nil || string(content) != expected {
				t.Fatalf("unexpected executable %q %v", content, err)
			}
			if _, err := os.Stat(filepath.Join(bin, "checked")); (err == nil) != success {
				t.Fatal("isolation check missing or ran unexpectedly")
			}
			entries, err := os.ReadDir(bin)
			if err != nil || len(entries) > 1 && !success || len(entries) > 2 {
				t.Fatal("unexpected remaining files", entries, err)
			}
			for name, value := range files {
				if content, err := os.ReadFile(filepath.Join(userHome, name)); err != nil || string(content) != value {
					t.Fatalf("changed %s", name)
				}
			}
		})
	}
}
