package gitenv

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"golang.org/x/sys/windows"
)

// CredentialRole runs before normal client startup and diagnostic logging.
const CredentialRole = "git-credential"
const pipePrefix = `\\.\pipe\lgtm-git-`

// Only the random pipe name travels with the command. Git for Windows
// passes a helper beginning with ! to its POSIX shell and appends the verb.
func lendToken(cmd *exec.Cmd, protocol, host, token string) (func(), error) {
	executable, err := os.Executable()
	if err != nil || !filepath.IsAbs(executable) || !filepath.IsAbs(cmd.Path) || !strings.EqualFold(filepath.Base(cmd.Path), "git.exe") {
		return nil, errToken
	}
	var random [32]byte
	rand.Read(random[:])
	id := hex.EncodeToString(random[:])
	name, err := windows.UTF16PtrFromString(pipePrefix + id)
	if err != nil {
		return nil, err
	}
	descriptor, err := platform.PrivateDescriptor()
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: descriptor}
	pipe, err := windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, MaxTokenBytes+2, sha256.Size, 0, &sa)
	if err != nil {
		return nil, err
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(pipe)
		return nil, err
	}
	helper := "!'" + strings.ReplaceAll(filepath.ToSlash(executable), "'", "'\\''") + "' " + CredentialRole + " " + id
	cmd.Env = AppendConfig(tokenCommandEnv(cmd.Env), Setting{"credential.helper", ""}, Setting{"credential.helper", helper}, Setting{"core.askPass", ""})
	done := make(chan struct{})
	go func(git string) {
		defer close(done)
		defer windows.CloseHandle(pipe)
		serveCredential(pipe, stop, git, executable, protocol, host, token)
	}(cmd.Path)
	return sync.OnceFunc(func() {
		windows.SetEvent(stop)
		<-done
		windows.CloseHandle(stop)
	}), nil
}

// Connect is the only operation before the handle enters Go's poller.
// If Git never asks, release wakes the wait and joins the canceled operation.
func connectHelper(pipe, stop windows.Handle) bool {
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(event)
	op := windows.Overlapped{HEvent: event}
	switch windows.ConnectNamedPipe(pipe, &op) {
	case nil, windows.ERROR_PIPE_CONNECTED:
		return true
	case windows.ERROR_IO_PENDING:
	default:
		return false
	}
	which, err := windows.WaitForMultipleObjects([]windows.Handle{stop, event}, false, 120_000)
	ready := err == nil && which == windows.WAIT_OBJECT_0+1
	if !ready {
		_ = windows.CancelIoEx(pipe, &op)
	}
	var count uint32
	return windows.GetOverlappedResult(pipe, &op, &count, true) == nil && ready
}

func imageMatches(process windows.Handle, expected string) bool {
	var path [32768]uint16
	n := uint32(len(path))
	return windows.QueryFullProcessImageName(process, 0, &path[0], &n) == nil && strings.EqualFold(windows.UTF16ToString(path[:n]), expected)
}

// A local peer with the same account could enumerate pipe names. Require
// the client executable below a live Git child of this service. Git can
// insert a remote transport and a shell between Git and its helper.
func helperPeer(pid uint32, git, executable string) bool {
	for depth := 0; depth < 16 && pid != 0; depth++ {
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if err != nil {
			return false
		}
		defer windows.CloseHandle(process)
		if depth == 0 && !imageMatches(process, executable) {
			return false
		}
		var info windows.PROCESS_BASIC_INFORMATION
		if windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil) != nil {
			return false
		}
		pid = uint32(info.InheritedFromUniqueProcessId)
		if pid == windows.GetCurrentProcessId() {
			return depth > 0 && imageMatches(process, git)
		}
	}
	return false
}

func serveCredential(pipe, stop windows.Handle, git, executable, protocol, host, token string) {
	if !connectHelper(pipe, stop) {
		return
	}
	var pid uint32
	if windows.GetNamedPipeClientProcessId(pipe, &pid) != nil || !helperPeer(pid, git, executable) {
		return
	}
	// Transfer ownership to os.File. Duplicate so the caller still owns pipe.
	var handle windows.Handle
	self := windows.CurrentProcess()
	if windows.DuplicateHandle(self, pipe, self, &handle, 0, false, windows.DUPLICATE_SAME_ACCESS) != nil {
		return
	}
	file := os.NewFile(uintptr(handle), "git credential")
	defer file.Close()
	if file.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return
	}
	var request [sha256.Size]byte
	if _, err := io.ReadFull(file, request[:]); err != nil || request != sha256.Sum256([]byte(protocol+"\x00"+host)) {
		return
	}
	if state, err := windows.WaitForSingleObject(stop, 0); err != nil || state != uint32(windows.WAIT_TIMEOUT) {
		return
	}
	data := binary.BigEndian.AppendUint16(nil, uint16(len(token)))
	data = append(data, token...)
	defer clear(data)
	if _, err := file.Write(data); err != nil {
		return
	}
	// Keep the server end open until the helper reads the entire reply.
	_, _ = io.ReadFull(file, request[:1])
}

// CredentialMain serves one Git get. No input or credential reaches a
// diagnostic, and store and erase never connect to the lending service.
func CredentialMain(args []string, input io.Reader, output io.Writer) int {
	if len(args) != 2 || len(args[0]) != 64 {
		return 1
	}
	if args[1] != "get" {
		return 0
	}
	if _, err := hex.DecodeString(args[0]); err != nil {
		return 1
	}
	request, ok := credentialQuestion(input)
	if !ok {
		return 1
	}
	name, err := windows.UTF16PtrFromString(pipePrefix + args[0])
	if err != nil {
		return 1
	}
	pipe, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
	if err != nil {
		return 1
	}
	file := os.NewFile(uintptr(pipe), "git credential")
	defer file.Close()
	var pid uint32
	if windows.GetNamedPipeServerProcessId(pipe, &pid) != nil {
		return 1
	}
	server, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 1
	}
	defer windows.CloseHandle(server)
	self, err := os.Executable()
	if err != nil || !imageMatches(server, self) || file.SetDeadline(time.Now().Add(5*time.Second)) != nil {
		return 1
	}
	if _, err := file.Write(request[:]); err != nil {
		return 1
	}
	var size [2]byte
	if _, err := io.ReadFull(file, size[:]); err != nil {
		return 1
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > MaxTokenBytes {
		return 1
	}
	token := make([]byte, n)
	defer clear(token)
	if _, err := io.ReadFull(file, token); err != nil {
		return 1
	}
	if _, err := file.Write([]byte{1}); err != nil {
		return 1
	}
	for _, b := range token {
		if b < '!' || b > '~' {
			return 1
		}
	}
	if _, err := io.WriteString(output, "username="+TokenUser+"\npassword="); err != nil {
		return 1
	}
	if _, err := output.Write(token); err != nil {
		return 1
	}
	if _, err := io.WriteString(output, "\n\n"); err != nil {
		return 1
	}
	return 0
}

// Windows environment names ignore case. Remove inherited prompt programs
// and tracing even when they use a different spelling from the client's.
func tokenCommandEnv(env []string) []string {
	if env == nil {
		env = os.Environ()
	}
	safe := make([]string, 0, len(env)+1)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		switch key {
		case "GIT_CONFIG_PARAMETERS", "GIT_ASKPASS", "SSH_ASKPASS", "GIT_TERMINAL_PROMPT", "GIT_CURL_VERBOSE":
			continue
		}
		if !strings.HasPrefix(key, "GIT_TRACE") {
			safe = append(safe, entry)
		}
	}
	return append(safe, "GIT_TERMINAL_PROMPT=0")
}
