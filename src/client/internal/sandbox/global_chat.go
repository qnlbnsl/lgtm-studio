package sandbox

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Only system executables, libraries, DNS and certificate data are needed.
// In particular, /opt, /usr/local and most of /etc can hold private files.
var chatSystemPaths = []string{
	"/bin", "/lib", "/lib32", "/lib64", "/usr/bin", "/usr/lib", "/usr/lib32", "/usr/lib64",
	"/usr/share/zoneinfo", "/usr/share/ca-certificates", "/usr/share/icu", "/System/Library",
	"/etc/ld.so.cache", "/etc/hosts", "/etc/host.conf", "/etc/nsswitch.conf",
	"/etc/resolv.conf", "/run/systemd/resolve/resolv.conf", "/run/systemd/resolve/stub-resolv.conf",
	"/etc/ssl/certs", "/etc/ssl/cert.pem", "/etc/pki/tls/certs/ca-bundle.crt",
}

// Recheck the launch in the guard. Never let a later mount, the search path
// or a replaced workspace broaden what the server requested.
func checkGlobalChat(spec Spec) error {
	if !spec.ReadOnlyCheckout || spec.AgentID != "" || spec.HarnessFolder == "" ||
		spec.GitFolder != "" || spec.AttachmentsFolder != "" || spec.SSHAuthSocket != "" ||
		spec.SigningKey != "" || len(spec.ReadOnlyFolders) != 0 || spec.ToolSocket != "" ||
		spec.HookSocket != "" || spec.ClientProgram != "" && spec.RelaySocket == "" ||
		spec.AgentFolderFile == nil || spec.AntigravityPathFilter {
		return errors.New("sandbox: unsafe global chat launch")
	}
	// The authenticated paths are created by the client before the handoff.
	// Recheck them before allowing a bind or a resolved Seatbelt path.
	for _, path := range []string{spec.AgentFolder, spec.HarnessFolder, spec.CodexSessionFolder, spec.CloudCredentialsFile} {
		if path == "" {
			continue
		}
		relative, err := filepath.Rel(spec.StateFolder, path)
		if err != nil || !filepath.IsLocal(relative) || relative == "." ||
			resolvePath(path) != filepath.Join(resolvePath(spec.StateFolder), relative) {
			return errors.New("sandbox: a private global chat path was redirected")
		}
		info, err := os.Lstat(path)
		if err != nil || path == spec.CloudCredentialsFile && !info.Mode().IsRegular() ||
			path != spec.CloudCredentialsFile && (!info.IsDir() || info.Mode().Perm() != 0700) {
			return errors.New("sandbox: a private global chat path changed")
		}
	}
	dir, err := openFolder(spec.AgentFolder)
	if err != nil {
		return err
	}
	defer dir.Close()
	named, err := dir.Stat()
	held, heldErr := spec.AgentFolderFile.Stat()
	if err != nil || heldErr != nil || !os.SameFile(named, held) {
		return errors.New("sandbox: global chat directory changed")
	}
	if _, err := dir.Readdirnames(1); err != io.EOF {
		return errors.New("sandbox: global chat directory is not empty")
	}
	return nil
}
