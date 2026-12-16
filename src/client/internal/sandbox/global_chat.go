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

// checkArchitectureTools checks the two paths that the dedicated Architecture agent's chat gets
// beyond an ordinary global chat: the socket of its start's tool server and the client program
// that the harness starts to reach it. The socket must be a socket and the program a regular file,
// and neither may lie in a folder that the chat can write, so the chat cannot replace them.
func checkArchitectureTools(spec Spec) error {
	unsafe := errors.New("sandbox: unsafe Architecture tools in a global chat launch")
	if !cleanAbsolute(spec.ToolSocket) || !cleanAbsolute(spec.ClientProgram) {
		return unsafe
	}
	socket, err := os.Lstat(spec.ToolSocket)
	if err != nil || socket.Mode()&os.ModeSocket == 0 {
		return unsafe
	}
	program, err := os.Stat(spec.ClientProgram)
	if err != nil || !program.Mode().IsRegular() {
		return unsafe
	}
	for _, path := range []string{spec.ToolSocket, spec.ClientProgram} {
		for _, writable := range []string{spec.AgentFolder, spec.HarnessFolder, spec.CodexSessionFolder} {
			if writable != "" && (within(path, writable) || within(resolvePath(path), resolvePath(writable))) {
				return unsafe
			}
		}
	}
	return nil
}

// Recheck the launch in the guard. Never let a later mount, the search path
// or a replaced workspace broaden what the server requested.
func checkGlobalChat(spec Spec) error {
	if !spec.ReadOnlyCheckout || spec.AgentID != "" || spec.HarnessFolder == "" ||
		spec.GitFolder != "" || spec.AttachmentsFolder != "" || spec.SSHAuthSocket != "" ||
		spec.SigningKey != "" || len(spec.ReadOnlyFolders) != 0 ||
		spec.HookSocket != "" || spec.AgentFolderFile == nil || spec.AntigravityPathFilter {
		return errors.New("sandbox: unsafe global chat launch")
	}
	if spec.ArchitectureTools {
		if err := checkArchitectureTools(spec); err != nil {
			return err
		}
	} else if spec.ToolSocket != "" || spec.ClientProgram != "" && spec.RelaySocket == "" {
		// A tool socket would give the chat every tool of its start, and the client program is
		// needed only to serve tools or the usage relay.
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
