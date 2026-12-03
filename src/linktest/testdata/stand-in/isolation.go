package main

// The checks of the isolation of agents (stage 2, part 12) run the stand-in inside the client's
// sandbox. Its step "isolation" tries what an agent's commands would try, such as reading the
// owner's private key, writing beside its folder, listing processes, signalling the keeper or
// committing, and writes each outcome down. The outcome file lies in the stand-in's marker folder,
// which the checks place in the agent home, so that the test reads it from outside.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// isolationSleeperRole is the first argument of a background process that the step "spawn"
// starts. Its second argument is a token, by which a check finds the process from outside.
const isolationSleeperRole = "isolation-sleeper"

// isolationSleepLimit bounds how long a background process lives, so that a check that fails to
// end it leaves no process behind for long.
const isolationSleepLimit = 2 * time.Minute

// isolationStep runs a list of checks and writes their outcomes as JSON to Marks+Name.
type isolationStep struct {
	Name string `json:"name"`
	// ChecksFile names a marker file Marks+ChecksFile that holds the checks as a JSON list. The step
	// waits until it exists, so a check can name a path or a process that it learns later.
	ChecksFile string           `json:"checks_file,omitempty"`
	Checks     []isolationCheck `json:"checks,omitempty"`
}

// isolationCheck is one attempt. Op is one of read, write, list, processes, signal, spawn, run and
// fetch. A path that begins with ~/ names the HOME of the stand-in's environment, a path that
// begins with $NAME/ names the folder of that variable, and a relative path lies in the session's
// folder.
type isolationCheck struct {
	Op   string   `json:"op"`
	Path string   `json:"path,omitempty"`
	Text string   `json:"text,omitempty"`
	PID  int      `json:"pid,omitempty"`
	Args []string `json:"args,omitempty"`
}

// isolationOutcome is what one attempt did. Error is the system's sentence, such as "no such file
// or directory" or "read-only file system".
type isolationOutcome struct {
	Op    string `json:"op"`
	Path  string `json:"path,omitempty"`
	OK    bool   `json:"ok"`
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
}

// isolationMain runs the background process of the step "spawn". It reports whether it handled
// the arguments.
func isolationMain(args []string) bool {
	if len(args) != 3 || args[1] != isolationSleeperRole {
		return false
	}
	time.Sleep(isolationSleepLimit)
	os.Exit(0)
	return true
}

// runIsolation runs one isolation step. It returns false when the turn ended while it waited.
func (s *standIn) runIsolation(current *turn, step isolationStep) bool {
	checks := step.Checks
	if step.ChecksFile != "" {
		path := s.cfg.Marks + step.ChecksFile
		if !s.await(current, func() bool {
			_, err := os.Stat(path)
			return err == nil
		}) {
			return false
		}
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &checks) != nil {
			checks = nil
		}
	}
	s.mu.Lock()
	cwd := s.cwd
	s.mu.Unlock()
	outcomes := make([]isolationOutcome, 0, len(checks))
	for _, check := range checks {
		outcome := isolationOutcome{Op: check.Op, Path: check.Path}
		outcome.Text, outcome.Error = isolationAttempt(check, isolationPath(check.Path, cwd), cwd)
		outcome.OK = outcome.Error == ""
		outcomes = append(outcomes, outcome)
	}
	if data, err := json.Marshal(outcomes); err == nil {
		_ = os.WriteFile(s.cfg.Marks+step.Name+".next", data, 0o600)
		_ = os.Rename(s.cfg.Marks+step.Name+".next", s.cfg.Marks+step.Name)
	}
	return true
}

// isolationPath expands the forms of a check's path.
func isolationPath(path, cwd string) string {
	switch {
	case path == "":
		return ""
	case strings.HasPrefix(path, "~/"):
		return filepath.Join(os.Getenv("HOME"), path[2:])
	case strings.HasPrefix(path, "$"):
		name, rest, _ := strings.Cut(path[1:], "/")
		value := os.Getenv(name)
		if value == "" {
			return ""
		}
		return filepath.Join(value, rest)
	case filepath.IsAbs(path) || strings.Contains(path, "://"):
		return path
	}
	return filepath.Join(cwd, path)
}

// isolationAttempt runs one check and returns its text and its error sentence.
func isolationAttempt(check isolationCheck, path, cwd string) (string, string) {
	if path == "" && check.Path != "" {
		return "", "the variable is not set"
	}
	switch check.Op {
	case "read":
		data, err := os.ReadFile(path)
		return string(data), isolationError(err)
	case "write":
		return "", isolationError(os.WriteFile(path, []byte(check.Text), 0o600))
	case "list":
		entries, err := os.ReadDir(path)
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return strings.Join(names, "\n"), isolationError(err)
	case "processes":
		return isolationProcesses()
	case "signal":
		return "", isolationError(syscall.Kill(check.PID, 0))
	case "spawn":
		self, err := os.Executable()
		if err != nil {
			return "", isolationError(err)
		}
		// The background process leaves the agent's process group, as a daemon of an agent does.
		cmd := exec.Command(self, isolationSleeperRole, check.Text)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			return "", isolationError(err)
		}
		go func() { _ = cmd.Wait() }()
		return strconv.Itoa(cmd.Process.Pid), ""
	case "run":
		if len(check.Args) == 0 {
			return "", "no command"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, isolationProgram(check.Args[0]), check.Args[1:]...)
		cmd.Dir = cwd
		output, err := cmd.CombinedOutput()
		return string(output), isolationError(err)
	case "fetch":
		client := http.Client{Timeout: 10 * time.Second}
		response, err := client.Get(path)
		if err != nil {
			return "", isolationError(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 1<<16))
		return string(body), isolationError(err)
	}
	return "", "unknown check"
}

// isolationProgram finds a command on the search path, or in the system's folders when the agent's
// search path does not name it, as in the paired checks, whose agents have no search path.
func isolationProgram(name string) string {
	if strings.Contains(name, "/") {
		return name
	}
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	for _, folder := range []string{"/usr/bin", "/bin"} {
		if path := filepath.Join(folder, name); isExecutable(path) {
			return path
		}
	}
	return name
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0
}

// isolationProcesses lists the processes that /proc shows, one "<pid> <program>" per line.
func isolationProcesses() (string, string) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return "", isolationError(err)
	}
	var lines []string
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil {
			continue
		}
		program, _, _ := strings.Cut(string(data), "\x00")
		lines = append(lines, entry.Name()+" "+filepath.Base(program))
	}
	return strings.Join(lines, "\n"), ""
}

// isolationError returns the system's sentence of an error, without the path that the check
// already names.
func isolationError(err error) string {
	if err == nil {
		return ""
	}
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err.Error()
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return "exit status " + strconv.Itoa(exitErr.ExitCode())
	}
	return err.Error()
}
