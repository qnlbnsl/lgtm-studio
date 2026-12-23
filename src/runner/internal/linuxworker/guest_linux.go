package linuxworker

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

func guestFiles(kernel, mounts string, interop bool) bool {
	if !strings.Contains(strings.ToLower(kernel), "microsoft-standard-wsl2") || interop || mounts == "" {
		return false
	}
	for line := range strings.Lines(mounts) {
		if strings.Contains(strings.ToLower(line), "drvfs") {
			return false
		}
	}
	return true
}

// Prepare checks the guest itself before reading a join token or opening
// any persistent state. The normal client still rechecks isolation on each
// scan and verifies the selected program again at launch.
func Prepare(ctx context.Context, version string, args []string) error {
	if len(args) < 2 || args[0] != version || !validArgs(args[1:]) {
		return errUsage
	}
	kernel, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return err
	}
	mounts, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir("/proc/sys/fs/binfmt_misc")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(strings.ToLower(entry.Name()), "wslinterop") {
			return errors.New("disable Windows process interop in the worker distribution")
		}
	}
	if !guestFiles(string(kernel), string(mounts), os.Getenv("WSL_INTEROP") != "") {
		return errors.New("the worker requires WSL 2 with Windows drive mounts and interop disabled")
	}
	u, err := user.Current()
	if err != nil || os.Geteuid() == 0 || u.Username != account || u.HomeDir != home || os.Getenv("HOME") != home || os.Getenv("PATH") != search {
		return errors.New("the worker requires its dedicated unprivileged account and home")
	}
	exe, err := os.Executable()
	if err != nil || exe != client || state.CheckParents(filepath.Dir(client)) != nil {
		return errors.New("the Linux client must be installed in a trusted location")
	}
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || !platform.PrivatePath(home, info) || state.CheckParents(home) != nil {
		return errors.New("the worker home must be private to its account")
	}
	if err := os.Chdir(home); err != nil {
		return err
	}
	if args[1] == "status" || args[1] == "end-agents" {
		return nil
	}
	scratch, err := os.MkdirTemp(home, ".worker-check-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	result := sandbox.Probe(ctx, sandbox.ProbeOptions{Home: home, StateFolder: scratch, ClientProgram: client, SearchPath: search})
	if result.Kind != sandbox.KindBubblewrap || result.State != sandbox.StateWorks {
		return errors.New("the Linux worker failed the bubblewrap isolation probe")
	}
	if err := checkJob(ctx, result.Program, scratch); err != nil {
		return err
	}
	if args[1] == "check" && len(args) == 3 {
		return checkLoopback(ctx, args[2])
	}
	return nil
}

// Check a test job separately. The job gets its own directory, no access
// to adjacent state, and an isolated network namespace with loopback only.
func checkJob(ctx context.Context, program, scratch string) error {
	job := filepath.Join(scratch, "work")
	if err := os.Mkdir(job, 0700); err != nil {
		return err
	}
	canary := filepath.Join(scratch, "private")
	if err := os.WriteFile(canary, []byte("private"), 0600); err != nil {
		return err
	}
	argv, env := sandbox.JobCommand(job, []string{"/bin/sh", "-ec", `test ! -e "$1"; test ! -e /mnt/c; printf ok > result`, "check", canary}, []string{"HOME=" + job, "PATH=" + search})
	wrapped, err := sandbox.WrapJob(program, scratch, []string{job}, nil, "", true, argv)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, wrapped.Path, wrapped.Args[1:]...)
	cmd.Dir, cmd.Env, cmd.ExtraFiles = "/", env, wrapped.ExtraFiles
	if err := cmd.Run(); err != nil {
		return errors.New("the Linux worker failed the isolated test job check")
	}
	data, err := os.ReadFile(filepath.Join(job, "result"))
	if err != nil || string(data) != "ok" {
		return errors.New("the test job did not write to its own folder")
	}
	return nil
}

// GuestStatus only exports the public routing fields. A key left by an
// interrupted join is reusable. A saved identity without its matching
// key or database must never be silently replaced.
func GuestStatus() (Status, error) {
	return readStatus(filepath.Join(home, ".local", "state", "lgtm-client"))
}

func readStatus(dir string) (Status, error) {
	result := Status{State: ready, Message: "The dedicated Linux worker is installed."}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	folder, err := state.Open(dir)
	if err != nil {
		return Status{}, err
	}
	defer folder.Close()
	paths := folder.Paths()
	server, err := enroll.LoadServer(folder)
	if errors.Is(err, enroll.ErrEnrollmentMissing) {
		if _, e := os.Lstat(paths.Store); !errors.Is(e, os.ErrNotExist) {
			return Status{}, enroll.ErrEnrollmentInvalid
		}
		if _, e := enroll.Load(paths.Key); e != nil && !errors.Is(e, enroll.ErrKeyMissing) {
			return Status{}, e
		}
		return result, nil
	}
	if err != nil {
		return Status{}, err
	}
	if _, err := enroll.LoadVerified(paths.Key, server.ClientPublicKey, nil); err != nil {
		return Status{}, err
	}
	info, err := os.Lstat(paths.Store)
	if err != nil || !info.Mode().IsRegular() || !platform.PrivatePath(paths.Store, info) || info.Size() == 0 {
		return Status{}, enroll.ErrEnrollmentInvalid
	}
	result.Enrolled, result.MachineID, result.Address = true, server.MachineID, server.Address
	return result, nil
}

// The local server is reachable from mirrored WSL networking. Do not use a
// proxy, follow a redirect or send any enrollment material for this check.
func checkLoopback(ctx context.Context, origin string) error {
	if !validArgs([]string{"check", origin}) {
		return errUsage
	}
	check := http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/healthz", nil)
	if err != nil {
		return err
	}
	response, err := check.Do(req)
	if err == nil {
		response.Body.Close()
		if response.StatusCode == http.StatusNoContent {
			return nil
		}
	}
	return errors.New("the worker cannot reach the desktop server. Check WSL 2 mirrored networking")
}
