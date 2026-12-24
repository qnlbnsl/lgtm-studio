package main_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSprint5ScriptedAgent(t *testing.T) {
	t.Parallel()
	buildCtx, cancelBuild := context.WithTimeout(t.Context(), time.Minute)
	defer cancelBuild()
	executable := filepath.Join(t.TempDir(), "scripted-agent")
	if err := exec.CommandContext(buildCtx, "go", "build", "-o", executable, ".").Run(); err != nil {
		t.Fatal("could not build the offline fixture")
	}

	const (
		promptParams = `{"sessionId":"fixture-session","prompt":[{"type":"text","text":"  Draw a café.\nThen say \"done\".  "}]}`
		prompt       = `{"jsonrpc":"2.0","id":"prompt-23","method":"session/prompt","params":` + promptParams + `}`
		permission   = `{"jsonrpc":"2.0","id":73,"method":"session/request_permission","params":{"sessionId":"fixture-session","toolCall":{"toolCallId":"fixture-tool","title":"Open fixture file"},"options":[{"optionId":"allow","name":"Allow once","kind":"allow_once"},{"optionId":"deny","name":"Reject once","kind":"reject_once"}]}}`
		refusal      = `{"outcome":{"outcome":"selected","optionId":"deny"}}`
	)

	t.Run("conversation", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		goalRead := filepath.Join(dir, "goal-read")
		firstRelease := filepath.Join(dir, "release-first")
		secondRelease := filepath.Join(dir, "release-second")
		refusalRead := filepath.Join(dir, "refusal-read")
		afterExit := filepath.Join(dir, "after-exit")
		const (
			first  = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"First"}}}}`
			second = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" second é"}}}}`
		)
		scenario := fmt.Sprintf(`{"steps":[
			{"expect_method":"initialize","expect_params":{"protocolVersion":1}},
			{"write_frame":{"jsonrpc":"2.0","result":{"protocolVersion":1}},"reply_to_last_request":true},
			{"expect_method":"session/new"},
			{"write_frame":{"jsonrpc":"2.0","result":{"sessionId":"fixture-session"}},"reply_to_last_request":true},
			{"expect_method":"session/prompt","expect_params":%s},
			{"mark_file":%q},
			{"wait_file":%q},
			{"write_frame":%s},
			{"wait_file":%q},
			{"write_frame":%s},
			{"write_frame":%s},
			{"expect_response":%s},
			{"mark_file":%q},
			{"write_frame":{"jsonrpc":"2.0","result":{"stopReason":"end_turn"}},"reply_to_last_request":true},
			{"exit":0},
			{"mark_file":%q}
		]}`, promptParams, goalRead, firstRelease, first, secondRelease, second, permission, refusal, refusalRead, afterExit)
		p := startScriptedAgent(t, executable, dir, scenario, `{"jsonrpc":"2.0","id":41,"method":"initialize","params":{"protocolVersion":1}}`+"\n")
		p.expectFrame(t, "initialize reply", `{"jsonrpc":"2.0","id":41,"result":{"protocolVersion":1}}`)
		p.sendFrame(t, fmt.Sprintf(`{"jsonrpc":"2.0","id":42,"method":"session/new","params":{"cwd":%q,"mcpServers":[]}}`, dir))
		p.expectFrame(t, "session reply", `{"jsonrpc":"2.0","id":42,"result":{"sessionId":"fixture-session"}}`)
		p.sendFrame(t, prompt)
		p.waitForMarker(t, goalRead, "goal read", nil)

		p.expectParked(t, "first update")
		writeFixtureFile(t, firstRelease, "")
		assertStreamableUpdate(t, p.expectFrame(t, "first update", first))
		p.expectParked(t, "second update")
		writeFixtureFile(t, secondRelease, "")
		assertStreamableUpdate(t, p.expectFrame(t, "second update", second))

		p.expectFrame(t, "permission request", permission)
		p.sendFrame(t, `{"jsonrpc":"2.0","id":73,"result":`+refusal+`}`)
		p.waitForMarker(t, refusalRead, "permission reply accepted", nil)
		p.expectFrame(t, "prompt reply", `{"jsonrpc":"2.0","id":"prompt-23","result":{"stopReason":"end_turn"}}`)
		if err := p.wait(t); err != nil {
			t.Fatal("the conversation did not exit successfully")
		}
		p.expectEOF(t)
		assertAbsent(t, afterExit, "a step ran after exit")
	})

	// Decision 41: a session that asks for start reports gets one after each prompt.
	t.Run("start reports", func(t *testing.T) {
		t.Parallel()
		const (
			recipe = `"_meta":{"claudeCode":{"options":{"settingSources":[]},"emitRawSDKMessages":[{"type":"system","subtype":"init"}]}}`
			text   = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"After the report"}}}}`
			second = `{"jsonrpc":"2.0","id":"prompt-24","method":"session/prompt","params":{"sessionId":"fixture-session","prompt":[{"type":"text","text":"Again."}]}}`
		)
		for _, tc := range []struct {
			name, meta string
			manual     bool
			reports    bool
		}{
			{name: "asked", meta: "," + recipe, reports: true},
			{name: "not asked"},
			{name: "manual scenario", meta: "," + recipe, manual: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				scenario := fmt.Sprintf(`{"manual_start_reports":%t,"steps":[
					{"expect_method":"session/new"},
					{"write_frame":{"jsonrpc":"2.0","result":{"sessionId":"fixture-session"}},"reply_to_last_request":true},
					{"expect_method":"session/prompt"},
					{"write_frame":%s},
					{"write_frame":{"jsonrpc":"2.0","result":{"stopReason":"end_turn"}},"reply_to_last_request":true},
					{"expect_method":"session/prompt"},
					{"write_frame":{"jsonrpc":"2.0","result":{"stopReason":"end_turn"}},"reply_to_last_request":true},
					{"exit":0}
				]}`, tc.manual, text)
				p := startScriptedAgent(t, executable, dir, scenario,
					fmt.Sprintf(`{"jsonrpc":"2.0","id":42,"method":"session/new","params":{"cwd":%q,"mcpServers":[]%s}}`, dir, tc.meta)+"\n")
				p.expectFrame(t, "session reply", `{"jsonrpc":"2.0","id":42,"result":{"sessionId":"fixture-session"}}`)
				report := fmt.Sprintf(`{"jsonrpc":"2.0","method":"_claude/sdkMessage","params":{"sessionId":"fixture-session","message":`+
					`{"type":"system","subtype":"init","cwd":%q,"mcp_servers":[],"plugins":[],"skills":[]}}}`, dir)
				p.sendFrame(t, prompt)
				if tc.reports {
					p.expectFrame(t, "start report of the first prompt", report)
				}
				assertStreamableUpdate(t, p.expectFrame(t, "first update", text))
				p.expectFrame(t, "first prompt reply", `{"jsonrpc":"2.0","id":"prompt-23","result":{"stopReason":"end_turn"}}`)
				p.sendFrame(t, second)
				if tc.reports {
					p.expectFrame(t, "start report of the later prompt", report)
				}
				p.expectFrame(t, "later prompt reply", `{"jsonrpc":"2.0","id":"prompt-24","result":{"stopReason":"end_turn"}}`)
				if err := p.wait(t); err != nil {
					t.Fatal("the reporting conversation did not exit successfully")
				}
				p.expectEOF(t)
			})
		}
	})

	for _, tc := range []struct {
		name   string
		step   string
		before string
		input  string
	}{
		{
			name:  "wrong method",
			step:  `{"expect_method":"session/prompt"}`,
			input: `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"fixture-session"}}`,
		},
		{
			name:  "changed prompt text",
			step:  `{"expect_method":"session/prompt","expect_params":` + promptParams + `}`,
			input: `{"jsonrpc":"2.0","id":"prompt-23","method":"session/prompt","params":{"sessionId":"fixture-session","prompt":[{"type":"text","text":"Draw a café.\nThen say \"done\"."}]}}`,
		},
		{
			name:   "wrong permission reply identifier",
			step:   `{"expect_response":` + refusal + `}`,
			before: `{"write_frame":` + permission + `},`,
			input:  `{"jsonrpc":"2.0","id":74,"result":` + refusal + `}`,
		},
		{
			name:   "wrong permission reply result",
			step:   `{"expect_response":` + refusal + `}`,
			before: `{"write_frame":` + permission + `},`,
			input:  `{"jsonrpc":"2.0","id":73,"result":{"outcome":{"outcome":"selected","optionId":"allow"}}}`,
		},
		{
			name:   "wrong permission reply version member case",
			step:   `{"expect_response":` + refusal + `}`,
			before: `{"write_frame":` + permission + `},`,
			input:  `{"JSONRPC":"2.0","id":73,"result":` + refusal + `}`,
		},
		{
			name:   "null permission reply method",
			step:   `{"expect_response":` + refusal + `}`,
			before: `{"write_frame":` + permission + `},`,
			input:  `{"jsonrpc":"2.0","id":73,"method":null,"result":` + refusal + `}`,
		},
		{
			name:  "parameter outside its pattern",
			step:  `{"expect_method":"session/new","expect_params":{"cwd":{"$match":"/fixture/[a-z]+"},"mcpServers":[]}}`,
			input: `{"jsonrpc":"2.0","id":42,"method":"session/new","params":{"cwd":"/fixture/abc/def","mcpServers":[]}}`,
		},
		{
			name:  "pattern in place of an object",
			step:  `{"expect_method":"session/new","expect_params":{"cwd":{"$match":".*"},"mcpServers":[]}}`,
			input: `{"jsonrpc":"2.0","id":42,"method":"session/new","params":{"cwd":{"path":"/fixture"},"mcpServers":[]}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			unexpected := filepath.Join(dir, "unexpected-acceptance")
			scenario := fmt.Sprintf(`{"steps":[%s%s,{"mark_file":%q},{"exit":0}]}`, tc.before, tc.step, unexpected)
			p := startScriptedAgent(t, executable, dir, scenario, tc.input+"\n")
			var exitErr *exec.ExitError
			if err := p.wait(t); !errors.As(err, &exitErr) || exitErr.ExitCode() <= 0 {
				t.Error("the fixture did not reject the mismatched frame with a failure exit")
			}
			assertAbsent(t, unexpected, "the mismatched frame reached the next step")
			if tc.before != "" {
				p.expectFrame(t, "permission request before rejection", permission)
			}
			p.expectEOF(t)
		})
	}

	// An expected object whose only member is $match accepts a string that its pattern matches whole.
	t.Run("parameter within its pattern", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		accepted := filepath.Join(dir, "accepted")
		scenario := fmt.Sprintf(`{"steps":[
			{"expect_method":"session/new","expect_params":{"cwd":{"$match":"/fixture/[a-z]+"},"mcpServers":[]}},
			{"mark_file":%q},
			{"exit":0}
		]}`, accepted)
		p := startScriptedAgent(t, executable, dir, scenario,
			`{"jsonrpc":"2.0","id":42,"method":"session/new","params":{"cwd":"/fixture/abc","mcpServers":[]}}`+"\n")
		if err := p.wait(t); err != nil {
			t.Fatalf("the fixture refused a parameter within its pattern: %v", err)
		}
		if _, err := os.Stat(accepted); err != nil {
			t.Error("the parameter within its pattern did not reach the next step")
		}
	})

	// A closed output ends the reader's input while the agent keeps running.
	t.Run("closed output keeps the agent running", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		closed := filepath.Join(dir, "output-closed")
		release := filepath.Join(dir, "release-exit")
		afterRelease := filepath.Join(dir, "after-release")
		scenario := fmt.Sprintf(`{"steps":[
			{"expect_method":"session/prompt"},
			{"close_output":true},
			{"mark_file":%q},
			{"wait_file":%q},
			{"mark_file":%q}
		]}`, closed, release, afterRelease)
		p := startScriptedAgent(t, executable, dir, scenario, prompt+"\n")
		p.expectEOF(t)
		p.waitForMarker(t, closed, "closed output", nil)
		select {
		case <-p.done:
			t.Fatal("the fixture exited when it closed its output")
		default:
		}
		assertAbsent(t, afterRelease, "the fixture passed its release before the release file existed")
		writeFixtureFile(t, release, "")
		if err := p.wait(t); err != nil {
			t.Error("the fixture did not exit cleanly after its release")
		}
		if _, err := os.Stat(afterRelease); err != nil {
			t.Error("the fixture did not reach the step after its release")
		}
	})

	t.Run("closed output is one action", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		unexpected := filepath.Join(dir, "unexpected-acceptance")
		scenario := fmt.Sprintf(`{"steps":[{"close_output":true,"mark_file":%q},{"mark_file":%q}]}`, unexpected, unexpected)
		p := startScriptedAgent(t, executable, dir, scenario, "")
		var exitErr *exec.ExitError
		if err := p.wait(t); !errors.As(err, &exitErr) || exitErr.ExitCode() <= 0 {
			t.Error("the fixture accepted a closed output with a second action")
		}
		assertAbsent(t, unexpected, "the fixture ran a step that combined a closed output with another action")
	})

	t.Run("child inherits the process group", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		marker := filepath.Join(dir, "child-identity")
		release := filepath.Join(dir, "release-parent")
		scenario := fmt.Sprintf(`{"steps":[{"spawn_child":%q},{"wait_file":%q},{"exit":0}]}`, marker, release)
		p := startScriptedAgent(t, executable, dir, scenario, "")
		var identity struct {
			PID  int `json:"pid"`
			PGID int `json:"pgid"`
		}
		p.waitForMarker(t, marker, "child identity", func(data []byte) bool {
			return json.Unmarshal(data, &identity) == nil
		})
		if identity.PID <= 1 || identity.PID == p.pid || identity.PGID != p.pid {
			t.Fatal("the marker did not identify a distinct child in the fixture process group")
		}
		child, err := os.FindProcess(identity.PID)
		if err != nil {
			t.Fatal("could not open the marked child process")
		}
		t.Cleanup(func() { _ = child.Release() })
		if group, err := syscall.Getpgid(identity.PID); err != nil || group != p.pid {
			t.Fatal("the marked child was not running in the fixture process group")
		}
		t.Cleanup(func() { stopScriptedChild(t, child, identity.PGID) })

		writeFixtureFile(t, release, "")
		if err := p.wait(t); err != nil {
			t.Fatal("the fixture did not exit after releasing the parent")
		}
		if group, err := syscall.Getpgid(identity.PID); err != nil || group != identity.PGID {
			t.Fatal("the marked child did not remain in its original process group after the adapter exited")
		}
		// A dead child can retain its process group until it is reaped.
		output, err := exec.CommandContext(p.ctx, "ps", "-o", "state=", "-p", strconv.Itoa(identity.PID)).Output()
		state := strings.TrimSpace(string(output))
		if err != nil || state == "" || strings.ContainsAny(state[:1], "ZX") {
			t.Fatal("the marked child was no longer live in its original process group after the adapter exited")
		}
		p.expectEOF(t)
	})
}

func stopScriptedChild(t *testing.T, child *os.Process, group int) {
	t.Helper()
	pid := child.Pid
	if actual, err := syscall.Getpgid(pid); errors.Is(err, syscall.ESRCH) {
		return
	} else if err != nil || actual != group {
		t.Error("could not verify the marked child for cleanup")
		return
	}
	if err := child.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Error("could not stop the marked child")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		if actual, err := syscall.Getpgid(pid); errors.Is(err, syscall.ESRCH) || (err == nil && actual != group) {
			return
		} else if err != nil {
			t.Error("could not check whether the marked child was reaped")
			return
		}
		select {
		case <-poll.C:
		case <-ctx.Done():
			t.Error("the marked child was not reaped during cleanup")
			return
		}
	}
}

type scriptedProcess struct {
	ctx    context.Context
	pid    int
	stdin  *os.File
	stdout *os.File
	reader *bufio.Reader
	done   chan struct{}
	err    error
}

func startScriptedAgent(t *testing.T, executable, dir, scenario, initialInput string) *scriptedProcess {
	t.Helper()
	script := filepath.Join(dir, "scenario.json")
	writeFixtureFile(t, script, scenario)
	input, stdin := fixturePipe(t)
	stdout, output := fixturePipe(t)
	if _, err := io.WriteString(stdin, initialInput); err != nil {
		t.Fatal("could not load the first frame into the fixture pipe")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	cmd := exec.Command(executable, script)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	cmd.Stdin, cmd.Stdout = input, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal("could not start the offline fixture")
	}
	_ = input.Close()
	_ = output.Close()
	p := &scriptedProcess{ctx: ctx, pid: cmd.Process.Pid, stdin: stdin, stdout: stdout, reader: bufio.NewReader(stdout), done: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		select {
		case <-p.done:
			return
		default:
			_ = syscall.Kill(-p.pid, syscall.SIGKILL)
		}
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			t.Error("the fixture process group did not stop during cleanup")
		}
	})
	return p
}

func fixturePipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal("could not open an anonymous fixture pipe")
	}
	t.Cleanup(func() { _ = r.Close() })
	t.Cleanup(func() { _ = w.Close() })
	return r, w
}

func (p *scriptedProcess) sendFrame(t *testing.T, frame string) {
	t.Helper()
	deadline, _ := p.ctx.Deadline()
	if err := p.stdin.SetWriteDeadline(deadline); err != nil {
		t.Fatal("could not bound the fixture input wait")
	}
	if _, err := io.WriteString(p.stdin, frame+"\n"); err != nil {
		t.Fatal("could not send the next fixture frame")
	}
}

func (p *scriptedProcess) expectFrame(t *testing.T, label, expected string) []byte {
	t.Helper()
	deadline, _ := p.ctx.Deadline()
	p.setReadDeadline(t, deadline)
	line, err := p.reader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("the fixture did not send a complete newline-delimited %s", label)
	}
	var got, want map[string]any
	if json.Unmarshal(line, &got) != nil || json.Unmarshal([]byte(expected), &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("the fixture sent the wrong %s", label)
	}
	return line
}

func (p *scriptedProcess) expectParked(t *testing.T, label string) {
	t.Helper()
	// Wait for any forbidden output while the test keeps the release file absent.
	p.setReadDeadline(t, time.Now().Add(100*time.Millisecond))
	if _, err := p.reader.Peek(1); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("the fixture did not wait for the release file before the %s", label)
	}
}

func (p *scriptedProcess) expectEOF(t *testing.T) {
	t.Helper()
	deadline, _ := p.ctx.Deadline()
	p.setReadDeadline(t, deadline)
	if _, err := p.reader.Peek(1); !errors.Is(err, io.EOF) {
		t.Fatal("the fixture did not close its output without extra bytes")
	}
}

func (p *scriptedProcess) setReadDeadline(t *testing.T, deadline time.Time) {
	t.Helper()
	if err := p.stdout.SetReadDeadline(deadline); err != nil {
		t.Fatal("could not bound the fixture output wait")
	}
}

func (p *scriptedProcess) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-p.done:
		return p.err
	case <-p.ctx.Done():
		t.Fatal("the fixture did not exit before the test deadline")
		return nil
	}
}

func (p *scriptedProcess) waitForMarker(t *testing.T, path, label string, ready func([]byte) bool) {
	t.Helper()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	stopped := false
	for {
		data, err := os.ReadFile(path)
		if err == nil && (ready == nil || ready(data)) {
			return
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("could not read the %s marker", label)
		}
		if stopped {
			t.Fatalf("the fixture exited before writing the %s marker", label)
		}
		select {
		case <-poll.C:
		case <-p.done:
			stopped = true
		case <-p.ctx.Done():
			t.Fatalf("the fixture did not write the %s marker before the test deadline", label)
		}
	}
}

func assertStreamableUpdate(t *testing.T, line []byte) {
	t.Helper()
	payload := bytes.LastIndex(line, []byte(`"text"`))
	for _, name := range []string{"method", "sessionId", "sessionUpdate", "type"} {
		header := bytes.Index(line, []byte(`"`+name+`"`))
		if header < 0 || header >= payload {
			t.Fatalf("the fixture update placed %s after the text payload", name)
		}
	}
}

func writeFixtureFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal("could not write a disposable fixture file")
	}
}

func assertAbsent(t *testing.T, path, message string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error(message)
	}
}
