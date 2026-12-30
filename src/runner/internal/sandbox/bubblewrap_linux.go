package sandbox

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SystemBubblewrap is the bubblewrap of the system. Ubuntu's AppArmor profile bwrap-userns-restrict
// lets only this path create a user namespace, so the runner prefers it (rule 6).
const SystemBubblewrap = "/usr/bin/bwrap"

// platformKind is the sandbox of this platform.
const platformKind = KindBubblewrap

// Choose returns the bubblewrap that the runner runs: the system's when it is trusted, otherwise the
// pinned copy from the adapter cache (rules 6 and 7). It reports false when neither exists.
func Choose(pinned string) (string, bool) {
	return chooseBubblewrap(SystemBubblewrap, pinned)
}

func chooseBubblewrap(system, pinned string) (string, bool) {
	if rootOwnedProgram(system) {
		return system, true
	}
	if pinned != "" && executableFile(pinned) {
		return pinned, true
	}
	return "", false
}

// rootOwnedProgram reports whether path, its link target, and every folder on the way belong to
// root and can be written by no one else: the rule that the harness scan applies to the folders of
// the system.
func rootOwnedProgram(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	link, err := os.Lstat(path)
	if err != nil || !ownedByRoot(link) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 || !trustedByRoot(info) {
		return false
	}
	for dir := filepath.Dir(resolved); ; dir = filepath.Dir(dir) {
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !trustedByRoot(info) {
			return false
		}
		if dir == "/" {
			return true
		}
	}
}

func ownedByRoot(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == 0
}

func trustedByRoot(info os.FileInfo) bool {
	return ownedByRoot(info) && info.Mode().Perm()&0o022 == 0
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o100 != 0
}

// BubblewrapCommand returns the command line that starts argv inside a sandbox of plan.
func BubblewrapCommand(program string, plan *Plan, argv []string) (Command, error) {
	if !filepath.IsAbs(program) || plan == nil || len(argv) == 0 {
		return Command{}, errors.New("sandbox: incomplete command")
	}
	args := []string{program,
		// Rules 19 to 22. Without a new session the processes stay in the guard's process group.
		"--die-with-parent", "--unshare-pid", "--unshare-ipc", "--unshare-uts",
	}
	if plan.LoopbackOnly {
		args = append(args, "--unshare-net")
	}
	var files []*os.File
	for _, row := range plan.Rows {
		switch row.Kind {
		case RowBind:
			args = append(args, map[bool]string{false: "--ro-bind", true: "--bind"}[row.Writable], row.Source, row.Target)
		case RowBindFD:
			if row.File == nil {
				return Command{}, errors.New("sandbox: a descriptor row without a descriptor: " + row.Target)
			}
			fd := strconv.Itoa(3 + len(files))
			files = append(files, row.File)
			args = append(args, map[bool]string{false: "--ro-bind-fd", true: "--bind-fd"}[row.Writable], fd, row.Target)
		case RowData:
			if row.File == nil {
				return Command{}, errors.New("sandbox: a data row without a descriptor: " + row.Target)
			}
			args = append(args, "--ro-bind-data", strconv.Itoa(3+len(files)), row.Target)
			files = append(files, row.File)
		case RowProc:
			args = append(args, "--proc", row.Target)
		case RowDev:
			args = append(args, "--dev", row.Target)
		case RowSymlink:
			args = append(args, "--symlink", row.Source, row.Target)
		case RowTmpfs:
			args = append(args, "--tmpfs", row.Target)
		case RowRemountRO:
			args = append(args, "--remount-ro", row.Target)
		default:
			return Command{}, errors.New("sandbox: unknown row")
		}
	}
	// Sprint B: a private network has its own namespace, and its first program waits until pasta
	// joined it (rule 52).
	netArgs, netFiles := plan.net.bubblewrapArgs(3 + len(files))
	args = append(args, netArgs...)
	files = append(files, netFiles...)
	if plan.Dir != "" {
		args = append(args, "--chdir", plan.Dir)
	}
	// Git discovery requires a read-only root. Seal it only after every mount,
	// including resolver targets outside the usual system directories.
	args = append(args, "--remount-ro", "/", "--")
	args = append(args, argv...)
	return Command{Path: program, Args: args, ExtraFiles: files}, nil
}

// bubblewrapVersion runs the program with --version. A version line "bubblewrap 0.11.0" gives
// "0.11.0". Another line, such as the one of the copy that Codex builds, is kept as it is.
func bubblewrapVersion(ctx context.Context, program string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(strings.TrimSpace(out.String()), "\n")
	line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "bubblewrap"))
	if line == "" {
		return "", errors.New("sandbox: bubblewrap printed no version")
	}
	if len(line) > maxVersionBytes {
		line = line[:maxVersionBytes]
	}
	return line, nil
}

// wrapCommand is the platform's command line of a sandbox.
func wrapCommand(program string, plan *Plan, argv []string) (Command, error) {
	return BubblewrapCommand(program, plan, argv)
}

// chooseProgram is the platform's choice of the sandbox program.
func chooseProgram(opts ProbeOptions) (string, bool) {
	system := opts.SystemBubblewrap
	if system == "" {
		system = SystemBubblewrap
	}
	return chooseBubblewrap(system, opts.Pinned)
}

// programVersion is the platform's version of the sandbox program.
func programVersion(ctx context.Context, program string) (string, error) {
	return bubblewrapVersion(ctx, program)
}
