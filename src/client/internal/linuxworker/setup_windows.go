package linuxworker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"golang.org/x/sys/windows/registry"
)

const (
	registrationRoot = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	markerName       = ".lgtm-worker-registration"
)

var (
	errPrerequisite = errors.New("Studio requires Windows Subsystem for Linux 2 on Windows 11 with mirrored networking enabled. Studio does not change Windows features or network settings")
	errConflict     = errors.New("the LGTM-Studio registration is incomplete or belongs to another installation. Studio will not replace it")
)

// Only accept the exact registration created by setup. A distribution with
// the same display name must not receive a token or even a status command.
func registration() (id, base string, err error) {
	root, err := registry.OpenKey(registry.CURRENT_USER, registrationRoot, registry.READ)
	if errors.Is(err, registry.ErrNotExist) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return "", "", err
	}
	for _, name := range names {
		sub, err := registry.OpenKey(root, name, registry.QUERY_VALUE)
		if err != nil {
			return "", "", err
		}
		dist, _, e := sub.GetStringValue("DistributionName")
		if e != nil || !strings.EqualFold(dist, distribution) {
			sub.Close()
			continue
		}
		folder, _, e := sub.GetStringValue("BasePath")
		version, _, vErr := sub.GetIntegerValue("Version")
		sub.Close()
		if e != nil || vErr != nil || version != 2 || id != "" {
			return "", "", errConflict
		}
		id, base = name, strings.TrimPrefix(folder, `\\?\`)
	}
	return id, base, nil
}

func registered() (string, error) {
	id, base, err := registration()
	if err != nil || id == "" {
		return "", err
	}
	if !platform.TrustedPath(base) {
		return "", errConflict
	}
	f, err := platform.Open(filepath.Join(base, markerName), os.O_RDONLY, 0)
	if err != nil {
		return "", errConflict
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !platform.Private(f, info) {
		return "", errConflict
	}
	data, err := io.ReadAll(io.LimitReader(f, 128))
	if err != nil || string(data) != id {
		return "", errConflict
	}
	return id, nil
}

func wsl(ctx context.Context, system string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, filepath.Join(system, "wsl.exe"), args...)
	cmd.Dir = system
	cmd.Env = []string{"SystemRoot=" + filepath.Dir(system)}
	return cmd
}

func available(ctx context.Context, system string) bool {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return wsl(ctx, system, "--status").Run() == nil
}

// setup is reached only by the explicit setup command after desktop consent.
// No install, feature change, network reconfiguration or unregister is attempted.
func setup(ctx context.Context, system, image, dir string) error {
	if !available(ctx, system) {
		return errPrerequisite
	}
	if id, err := registered(); err != nil || id != "" {
		return errConflict
	}
	bundled, archive, checksum, err := openBundle()
	if err != nil {
		return err
	}
	defer archive.Close()
	defer checksum.Close()
	if !strings.EqualFold(bundled, image) {
		return errBundleMissing
	}
	if filepath.Clean(dir) != dir || !platform.TrustedPath(filepath.Dir(dir)) {
		return errors.New("the worker needs a new folder under private local application data")
	}
	if err := verifyBundle(archive, checksum); err != nil {
		return err
	}
	if err := platform.Mkdir(dir); err != nil {
		return fmt.Errorf("cannot create a fresh worker folder: %w", err)
	}
	// Never unregister or delete on failure. Import can partially succeed.
	if err := wsl(ctx, system, "--import", distribution, dir, bundled, "--version", "2").Run(); err != nil {
		return errors.New("Windows could not import the Studio worker. Check WSL 2 and available disk space")
	}
	id, base, err := registration()
	if err != nil || id == "" || !strings.EqualFold(dir, base) || !platform.TrustedPath(dir) {
		return errConflict
	}
	f, err := platform.Open(filepath.Join(dir, markerName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(id)
	return errors.Join(err, f.Sync(), f.Close())
}

func status(ctx context.Context, system, version string) Status {
	if !available(ctx, system) {
		return Status{State: unavailable, Message: errPrerequisite.Error()}
	}
	id, err := registered()
	if err != nil {
		return Status{State: unavailable, Message: errConflict.Error()}
	}
	if id == "" {
		return Status{State: setupRequired, Message: "Studio needs permission to import a dedicated Linux worker. Existing distributions will be left alone."}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	result, old, err := inspect(ctx, system, version)
	if err != nil {
		return Status{State: unavailable, Message: "The Linux worker is incompatible or its private state is unavailable. Check the installed Studio version, disabled drive mounts and disabled Windows interop."}
	}
	if result.State == upgradeRequired {
		result.UpgradeID = upgradeID(id, old, version)
	}
	return result
}

// Only the image next to this installed executable is eligible for import
// or update. An upgrade never accepts a path or binary from the caller.
var errBundleMissing = errors.New("the trusted Studio worker image is missing. Repair the desktop installation")

func openBundle() (string, *os.File, *os.File, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", nil, nil, err
	}
	bundled := filepath.Join(filepath.Dir(filepath.Dir(exe)), "worker", "rootfs.tar")
	if !platform.TrustedPath(bundled) || !platform.TrustedPath(bundled+".sha256") {
		return "", nil, nil, errBundleMissing
	}
	archive, err := platform.Open(bundled, os.O_RDONLY, 0)
	if err != nil {
		return "", nil, nil, err
	}
	checksum, err := platform.Open(bundled+".sha256", os.O_RDONLY, 0)
	if err != nil {
		archive.Close()
		return "", nil, nil, err
	}
	return bundled, archive, checksum, nil
}

// Only status may query the old release. Normal commands still pass the
// exact desktop version, including when the owner declines an upgrade.
func inspect(ctx context.Context, system, version string) (Status, string, error) {
	return inspectWorker(version, func(argv []string) ([]byte, error) {
		return wsl(ctx, system, argv...).Output()
	})
}

// Recheck the registration after reading the archive, which can take minutes.
func upgrade(ctx context.Context, system, version string, options []string, stdout io.Writer) error {
	if len(options) != 0 && (len(options) != 2 || options[0] != "--end-agents" && options[0] != "--request") {
		return errUsage
	}
	id, err := registered()
	if err != nil || id == "" {
		return errConflict
	}
	result, old, err := inspect(ctx, system, version)
	if err != nil || result.State != upgradeRequired {
		return errUpgrade
	}
	_, archive, checksum, err := openBundle()
	if err != nil {
		return err
	}
	defer archive.Close()
	defer checksum.Close()
	data, err := bundledClient(archive, checksum)
	if err != nil {
		return err
	}
	if current, err := registered(); err != nil || current != id {
		return errConflict
	}
	argv, err := installCommand(old, version, data)
	if err != nil {
		return err
	}
	return runUpgrade(upgradeID(id, old, version), argv, options, stdout, func(args []string) ([]byte, error) {
		cmd := wsl(ctx, system, args...)
		cmd.Stdin = bytes.NewReader(data)
		return cmd.Output()
	})
}
