package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"golang.org/x/sys/windows"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winjob"
)

// Windows jobs contain the process tree of a Git command. They cannot
// enforce an agent's filesystem policy or isolate a harness account.
func runWorktreeGit(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = time.Second
	job, err := winjob.Start(cmd)
	if err != nil {
		return err
	}
	defer job.Close()
	return cmd.Wait()
}

// The native client has no verified agent sandbox or Unix keeper. Refuse
// the private executable roles too, even when called outside the client.
const nativeAgentExecution = false
const keeperSocketLimit = 0

func GuardMain() int  { return 1 }
func KeeperMain() int { return 1 }

func startGuard(context.Context, guardSpec) (*guardProcess, error) {
	return nil, errIsolationUnavailable
}

func (*Runner) spawnKeeper(context.Context, *lead, *linkv1.StartAgent, adapterLaunch) (*keeperLink, error) {
	return nil, errIsolationUnavailable
}

// A journal from a Unix worker must never authorize a Windows client to
// signal a process, infer a reboot, or release a claimed checkout.
func endKeeperProcess(guardJournal) bool               { return false }
func nativeGuardBoot() (string, error)                 { return "", errGuardUnproved }
func nativeGuardProcess(int) (guardProcessInfo, error) { return guardProcessInfo{}, errGuardUnproved }
func nativeGuardCensus(int) ([]guardMember, error)     { return nil, errGuardUnproved }

func disableAntigravityEcho(*os.File) error         { return errIsolationUnavailable }
func resizeSignInTerminal(*os.File, uint32, uint32) {}

// Git for Windows understands this spelling for both hooks and configuration.
const worktreeGitNull = "/dev/null"

func findWorktreeGit() string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		path := filepath.Join(dir, "git.exe")
		if !platform.TrustedPath(path) {
			continue
		}
		file, err := platform.Open(path, os.O_RDONLY, 0)
		if err == nil {
			file.Close()
			return path
		}
	}
	return ""
}

func removeEmptyChatDir(path string) {
	if name, err := windows.UTF16PtrFromString(path); err == nil {
		_ = windows.RemoveDirectory(name)
	}
}
