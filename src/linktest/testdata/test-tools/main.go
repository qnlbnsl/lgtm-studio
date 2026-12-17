// The test-tools program stands in for the tools of the shipped test settings.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
)

type invocation struct {
	Tool string
	Args []string
	Item string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	// The runner can launch a tool with a bare name in argv[0]. Resolve it on
	// the same search path to find the journal beside that runner's aliases.
	path, err := exec.LookPath(os.Args[0])
	if err != nil {
		return err
	}
	bin := filepath.Dir(path)
	call := invocation{Tool: filepath.Base(path), Args: os.Args[1:]}
	if slices.Equal(call.Args, []string{"--version"}) {
		versions := map[string]string{"node": "v22.0.0", "pnpm": "9.0.0", "uv": "uv 0.9.0"}
		if version, ok := versions[call.Tool]; ok {
			fmt.Println(version)
			return nil
		}
	}
	if call.Tool == "go" && slices.Equal(call.Args, []string{"version"}) {
		return realGo(bin, call.Args)
	}

	var commandErr error
	switch call.Tool {
	case "go":
		commandErr = realGo(bin, call.Args)
	case "pnpm":
		if !slices.Equal(call.Args, []string{"install", "--frozen-lockfile"}) {
			commandErr = unexpected(call)
		}
	case "uv":
		if !slices.Equal(call.Args, []string{"sync"}) {
			commandErr = unexpected(call)
		}
	case "playwright":
		call.Item, commandErr = playwright(call)
	case "pytest":
		call.Item, commandErr = pytest(call)
	default:
		commandErr = unexpected(call)
	}
	return errors.Join(commandErr, record(bin, call))
}

func realGo(bin string, args []string) error {
	cmd := exec.Command(filepath.Join(bin, "go-real"), args...)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func playwright(call invocation) (string, error) {
	switch {
	case slices.Equal(call.Args, []string{"install", "chromium"}):
		return "", nil
	case slices.Equal(call.Args, []string{"test", "--list", "--reporter=json", "--pass-with-no-tests"}):
		return "", playwrightReport()
	case len(call.Args) == 6 && call.Args[0] == "test" &&
		slices.Equal(call.Args[2:5], []string{"--reporter=line", "--workers=1", "--output"}):
		return playwrightFile(call.Args[1])
	default:
		return "", unexpected(call)
	}
}

func playwrightReport() error {
	files, err := filepath.Glob("specs/*.spec.ts")
	if err != nil {
		return err
	}
	type suite struct {
		File string `json:"file"`
	}
	report := struct {
		Config struct {
			RootDir string `json:"rootDir"`
		} `json:"config"`
		Suites []suite `json:"suites"`
	}{}
	report.Config.RootDir = "specs"
	for _, file := range files {
		// Playwright can report the same file once for each project.
		entry := suite{File: filepath.Base(file)}
		report.Suites = append(report.Suites, entry, entry)
	}
	data, err := json.Marshal(report)
	if err != nil {
		return err
	}
	return os.WriteFile(os.Getenv("PLAYWRIGHT_JSON_OUTPUT_FILE"), data, 0o600)
}

func playwrightFile(pattern string) (string, error) {
	filter, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	files, err := filepath.Glob("specs/*.spec.ts")
	if err != nil {
		return "", err
	}
	var selected []string
	for _, file := range files {
		path, err := filepath.Abs(file)
		if err != nil {
			return "", err
		}
		if filter.MatchString(filepath.ToSlash(path)) {
			selected = append(selected, file)
		}
	}
	if len(selected) != 1 {
		return "", fmt.Errorf("the Playwright filter %q selected %v, want one test file", pattern, selected)
	}
	return filepath.ToSlash(selected[0]), nil
}

func pytest(call invocation) (string, error) {
	files, err := filepath.Glob("tests/test_*.py")
	if err != nil {
		return "", err
	}
	switch {
	case slices.Equal(call.Args, []string{"--collect-only", "-q"}):
		for _, file := range files {
			fmt.Printf("%s::test_first\n%s::test_second\n", file, file)
		}
		return "", nil
	case len(call.Args) == 3 && slices.Equal(call.Args[:2], []string{"-q", "--"}):
		selected, err := filepath.Abs(call.Args[2])
		if err != nil {
			return "", err
		}
		for _, file := range files {
			path, err := filepath.Abs(file)
			if err != nil {
				return "", err
			}
			if path == selected {
				return filepath.ToSlash(file), nil
			}
		}
	}
	return "", unexpected(call)
}

func unexpected(call invocation) error {
	return fmt.Errorf("unexpected %s arguments %q", call.Tool, call.Args)
}

func record(bin string, call invocation) error {
	data, err := json.Marshal(call)
	if err != nil {
		return err
	}
	if socket := filepath.Join(bin, "log.sock"); isSocket(socket) {
		conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: socket, Net: "unix"})
		if err != nil {
			return err
		}
		defer conn.Close()
		if _, err = conn.Write(append(data, '\n')); err != nil {
			return err
		}
		if err = conn.CloseWrite(); err != nil {
			return err
		}
		_, err = io.ReadFull(conn, make([]byte, 1))
		return err
	}
	journal, err := os.OpenFile(filepath.Join(bin, "commands.jsonl"), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	// Append each entry in one write so parallel test items do not mix records.
	_, err = journal.Write(append(data, '\n'))
	return errors.Join(err, journal.Close())
}
func isSocket(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}
