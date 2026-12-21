//go:build linux

package testrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMemoryCapRequiresAUsableScope(t *testing.T) {
	// Serial. A concurrent fork can keep the fake scope programs open for writing during exec.
	controllers, err := os.ReadFile(filepath.Join(cgroupRoot, "cgroup.controllers"))
	if err != nil || !containsWord(string(controllers), "memory") {
		t.Skip("The fixture needs the Linux memory controller.")
	}
	bin := t.TempDir()
	for name, script := range map[string]string{
		"systemctl":   "printf '/\\n'",
		"systemd-run": "test \"$PROBE_AVAILABLE\" = yes",
	} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	env := []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if memoryCapSupported(t.Context(), append(env, "PROBE_AVAILABLE=no")) {
		t.Error("The runner advertised a cap although the user manager refused its scope.")
	}
	if !memoryCapSupported(t.Context(), append(env, "PROBE_AVAILABLE=yes")) {
		t.Error("The runner did not advertise a cap after its scope succeeded.")
	}
}

// Only the scope that systemd marks as killed at the cap receives the memory outcome.
func TestMemoryCapAttributesTheScope(t *testing.T) {
	// Serial. A concurrent fork can keep the fake scope programs open for writing during exec.
	root := t.TempDir()
	writeTool := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte("#!/bin/sh\nset -eu\n"+script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeTool("systemd-run", `
scope=
while [ "$1" != -- ]; do
	case "$1" in --unit=*) scope=${1#--unit=} ;; esac
	shift
done
shift
count=0
if [ -f "$FIXTURE/count" ]; then read -r count < "$FIXTURE/count"; fi
count=$((count + 1))
echo "$count" > "$FIXTURE/count"
printf 'oom %s\noom_kill %s\n' "$count" "$count" > "$FIXTURE/memory.events"
printf 'oom %s\noom_kill 0\n' "$count" > "$FIXTURE/memory.events.local"
if [ "$#" -gt 0 ] && echo "$*" | grep -q hog; then
	printf 'oom-kill' > "$FIXTURE/result-$scope"
fi
exec "$@"
`)
	writeTool("systemctl", `
case "$2" in
	show) cat "$FIXTURE/result-$3" 2>/dev/null ;;
	reset-failed) rm -f "$FIXTURE/result-$3" ;;
esac
`)
	env := []string{"PATH=" + root + ":/usr/bin:/bin", "FIXTURE=" + root}
	suiteEnv := []string{"PATH=/usr/bin:/bin", "FIXTURE=" + root}
	launch := &launcher{cap: &memoryCap{env: env, group: root}, extraEnv: []string{
		"DBUS_SESSION_BUS_ADDRESS=fixture", "XDG_RUNTIME_DIR=fixture",
	}}
	run := func(script string) itemResult {
		t.Helper()
		ctx := t.Context()
		result := launch.run(ctx, process{argv: []string{"sh", "-c", script}, env: suiteEnv, limit: time.Second})
		return judge(script, result, result.exitCode == 0, false)
	}
	failed := run("echo assertion; exit 1")
	if failed.outcome != outcomeFailed || failed.output != "assertion\n" {
		t.Errorf("An ordinary failure ended as %v with %q.", failed.outcome, failed.output)
	}
	hog := run("echo hog; kill -KILL $$")
	if hog.outcome != outcomeMemoryCap || !strings.Contains(hog.output, "hog\n"+memoryCapWords) {
		t.Errorf("The killed scope ended as %v with %q.", hog.outcome, hog.output)
	}
	prep := &Suite{Prepare: []string{"echo prep-hog; kill -KILL $$"}}
	output, err := runPrepare(t.Context(), launch, prep, root, suiteEnv)
	if err == nil || !strings.HasSuffix(output, "prep-hog\n"+memoryCapWords) {
		t.Errorf("The killed preparation returned %q, %v.", output, err)
	}
	clean := run(`test -z "${DBUS_SESSION_BUS_ADDRESS+x}${XDG_RUNTIME_DIR+x}"`)
	if clean.outcome != outcomePassed {
		t.Errorf("The test process received the session environment: %q.", clean.output)
	}
	if scopes, err := filepath.Glob(filepath.Join(root, "result-*")); err != nil || len(scopes) != 0 {
		t.Errorf("The failed scope was left behind: %v, %v.", scopes, err)
	}
}

// A Docker database must be placed under the cap and removed if membership cannot be verified.
func TestCappedDockerDatabaseRejectsUnverifiedMembership(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	log := filepath.Join(root, "docker.log")
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$DOCKER_LOG"
case "$1" in
	run) printf '%064d\n' 1 ;;
	inspect) printf '0\n' ;;
	rm) ;;
	*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	starter := postgresStarter{
		launch: &launcher{cap: &memoryCap{group: "/sys/fs/cgroup/user.slice/lgtm.slice/lgtm-tests.slice"}},
		env:    []string{"PATH=" + root, "DOCKER_LOG=" + log},
	}
	ctx := t.Context()
	// The legacy readiness loop exits after its first failed check once this context is canceled.
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	db, err := starter.startDocker(ctx, "job", "password", false)
	if db != nil || err == nil || !strings.Contains(err.Error(), "outside the memory cap") {
		t.Errorf("The unchecked database returned %v, %v.", db, err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	actual := string(data)
	if !strings.Contains(actual, "--cgroup-parent /user.slice/lgtm.slice/lgtm-tests.slice") ||
		!strings.Contains(actual, "\ninspect ") || !strings.Contains(actual, "\nrm --force --volumes ") ||
		strings.Contains(actual, "\nexec ") {
		t.Errorf("The Docker database was started or removed incorrectly: %s", actual)
	}
}
