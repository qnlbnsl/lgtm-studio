package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/winjob"
)

func shellPath(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		key, value, ok := strings.Cut(env[i], "=")
		if ok && strings.EqualFold(key, "SHELL") && filepath.IsAbs(value) {
			return value
		}
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "cmd.exe")
}

func alive(pid int) bool {
	proc, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	state, err := windows.WaitForSingleObject(proc, 0)
	return err == nil && state == uint32(windows.WAIT_TIMEOUT)
}

func detachKeeper(cmd *exec.Cmd) {
	cmd.Dir = filepath.Dir(cmd.Path)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
}

func releaseHandoff() {
	_ = os.Stdin.Close()
	_ = os.Stdout.Close()
	_ = os.Stderr.Close()
}

// The owner shell uses a Windows pseudoconsole. Keep the input and output
// independent so a blocked write never prevents draining the display.
type shellProcess struct {
	input, output *os.File
	job           *winjob.Job
	process       windows.Handle
	mu            sync.Mutex
	console       windows.Handle
	cols, rows    uint16
}

func startShell(h handoff, _ string) (*shellProcess, *os.File, error) {
	// Older systems do not export the ConPTY entry points.
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	for _, name := range []string{"CreatePseudoConsole", "ResizePseudoConsole", "ClosePseudoConsole"} {
		if err := kernel.NewProc(name).Find(); err != nil {
			return nil, nil, err
		}
	}
	reader, input, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	defer reader.Close()
	output, writer, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, nil, err
	}
	defer writer.Close()
	s := &shellProcess{input: input, output: output, cols: h.Cols, rows: h.Rows}
	err = windows.CreatePseudoConsole(windows.Coord{X: int16(h.Cols), Y: int16(h.Rows)}, windows.Handle(reader.Fd()), windows.Handle(writer.Fd()), 0, &s.console)
	if err == nil {
		s.job, err = winjob.New()
		if err == nil {
			err = s.launch(h)
			if err == nil {
				return s, nil, nil
			}
			_ = s.job.Close()
		}
	}
	_ = s.Close()
	return nil, nil, err
}

// The Windows environment block is a sorted array of terminated UTF-16
// strings followed by an additional terminator. Never inherit keeper secrets.
func shellEnvironment(entries []string) ([]uint16, error) {
	env := slices.Clone(entries)
	slices.SortFunc(env, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	var block []uint16
	for _, entry := range env {
		encoded, err := windows.UTF16FromString(entry)
		if err != nil {
			return nil, err
		}
		block = append(block, encoded...)
	}
	if len(block) == 0 {
		block = append(block, 0)
	}
	return append(block, 0), nil
}

func (s *shellProcess) launch(h handoff) error {
	app, err := windows.UTF16PtrFromString(h.Shell)
	if err != nil {
		return err
	}
	args := []string{h.Shell}
	if strings.EqualFold(filepath.Base(h.Shell), "cmd.exe") {
		args = append(args, "/d")
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(h.Cwd)
	if err != nil {
		return err
	}
	env, err := shellEnvironment(h.Env)
	if err != nil {
		return err
	}
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return err
	}
	defer attrs.Delete()
	// PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE takes the opaque HPCON pointer
	// itself, unlike attributes that take the address of a handle.
	console := *(*unsafe.Pointer)(unsafe.Pointer(&s.console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, console, unsafe.Sizeof(s.console)); err != nil {
		return err
	}
	startup := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	startup.Cb = uint32(unsafe.Sizeof(startup))
	var proc windows.ProcessInformation
	const flags = windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED
	if err := windows.CreateProcess(app, line, nil, nil, false, flags, &env[0], dir, &startup.StartupInfo, &proc); err != nil {
		return err
	}
	defer windows.CloseHandle(proc.Thread)
	if err = s.job.Assign(proc.Process); err == nil {
		_, err = windows.ResumeThread(proc.Thread)
	}
	if err != nil {
		_ = windows.TerminateProcess(proc.Process, 1)
		windows.CloseHandle(proc.Process)
		return err
	}
	s.process = proc.Process
	return nil
}

func (s *shellProcess) Read(p []byte) (int, error)  { return s.output.Read(p) }
func (s *shellProcess) Write(p []byte) (int, error) { return s.input.Write(p) }
func (s *shellProcess) Close() error {
	err := errors.Join(s.input.Close(), s.output.Close())
	s.closeConsole()
	return err
}

func (s *shellProcess) closeConsole() {
	s.mu.Lock()
	handle := s.console
	s.console = 0
	s.mu.Unlock()
	if handle != 0 {
		windows.ClosePseudoConsole(handle)
	}
}

func (s *shellProcess) kill()  { _ = s.job.Kill() }
func (k *keeper) hangupShell() { k.shell.kill() }

func (s *shellProcess) wait() int32 {
	code := uint32(1)
	if _, err := windows.WaitForSingleObject(s.process, windows.INFINITE); err == nil {
		_ = windows.GetExitCodeProcess(s.process, &code)
	}
	windows.CloseHandle(s.process)
	_ = s.job.Close()
	// ConPTY can write a final frame on close. The output reader is still live.
	s.closeConsole()
	return int32(code)
}

func (s *shellProcess) resize(cols, rows uint16) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.console == 0 {
		return ErrDetached
	}
	if err := windows.ResizePseudoConsole(s.console, windows.Coord{X: int16(cols), Y: int16(rows)}); err != nil {
		return err
	}
	s.cols, s.rows = cols, rows
	return nil
}

// A bare file handle is not a Windows console. Never substitute ordinary
// pipes for a terminal supplied by an agent's isolation guard.
func agentSize(master io.ReadWriteCloser) (int, int, error) {
	s, ok := master.(*shellProcess)
	if !ok {
		return 0, 0, ErrAgentTerminal
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return int(s.cols), int(s.rows), nil
}

func resizeAgentMaster(master io.ReadWriteCloser, cols, rows uint16) error {
	s, ok := master.(*shellProcess)
	if !ok {
		return ErrDetached
	}
	return s.resize(cols, rows)
}
