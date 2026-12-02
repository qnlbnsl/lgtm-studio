// Command scripted-agent plays a local Agent Client Protocol scenario.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"reflect"
	"regexp"
	"syscall"
	"time"
)

type step struct {
	ExpectMethod       string          `json:"expect_method"`
	ExpectParams       json.RawMessage `json:"expect_params"`
	WriteFrame         json.RawMessage `json:"write_frame"`
	ReplyToLastRequest bool            `json:"reply_to_last_request"`
	ExpectResponse     json.RawMessage `json:"expect_response"`
	WaitFile           string          `json:"wait_file"`
	MarkFile           string          `json:"mark_file"`
	SpawnChild         string          `json:"spawn_child"`
	Exit               *int            `json:"exit"`
	// CloseOutput closes the agent's output and keeps the agent running.
	CloseOutput bool `json:"close_output"`
}

type frame struct {
	ID        json.RawMessage
	Method    string
	HasMethod bool
	Params    json.RawMessage
	Result    json.RawMessage
	Error     json.RawMessage
}

type player struct {
	input      *bufio.Reader
	incomingID json.RawMessage
	outgoingID json.RawMessage
	spawned    bool

	// A session that asked for start reports gets one after each prompt,
	// unless the scenario writes its own reports.
	manualReports bool
	reports       bool
	cwd           string
}

// startReport is the adapter's start report for a clean session. It names the
// working directory of session/new and lists no tool server, plugin or skill.
type startReport struct {
	Version string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  struct {
		SessionID string `json:"sessionId"`
		Message   struct {
			Type       string            `json:"type"`
			Subtype    string            `json:"subtype"`
			CWD        string            `json:"cwd"`
			MCPServers []json.RawMessage `json:"mcp_servers"`
			Plugins    []json.RawMessage `json:"plugins"`
			Skills     []string          `json:"skills"`
		} `json:"message"`
	} `json:"params"`
}

func main() {
	var status int
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "--child":
		err = runChild(os.Args[2])
	case len(os.Args) == 2 && os.Args[1] != "--child":
		status, err = play(os.Args[1])
	default:
		err = errors.New("Use scripted-agent with one scenario file.")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		status = 1
	}
	os.Exit(status)
}

func play(path string) (int, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, errors.New("Could not read the scenario.")
	}
	var scenario struct {
		Steps         []step `json:"steps"`
		ManualReports bool   `json:"manual_start_reports"`
	}
	if json.Unmarshal(data, &scenario) != nil || scenario.Steps == nil {
		return 0, errors.New("The scenario must contain a steps array.")
	}

	p := player{input: bufio.NewReader(os.Stdin), manualReports: scenario.ManualReports}
	for index, current := range scenario.Steps {
		if err := p.run(current); err != nil {
			return 0, fmt.Errorf("Step %d failed. %w", index+1, err)
		}
		if current.Exit != nil {
			return *current.Exit, nil
		}
	}
	return 0, nil
}

func (p *player) run(s step) error {
	actions := 0
	for _, present := range []bool{
		s.ExpectMethod != "", s.WriteFrame != nil, s.ExpectResponse != nil,
		s.WaitFile != "", s.MarkFile != "", s.SpawnChild != "", s.Exit != nil,
		s.CloseOutput,
	} {
		if present {
			actions++
		}
	}
	if actions != 1 || (s.ExpectParams != nil && s.ExpectMethod == "") ||
		(s.ReplyToLastRequest && s.WriteFrame == nil) {
		return errors.New("A step must specify one action with its own options.")
	}

	switch {
	case s.ExpectMethod != "":
		message, err := p.read()
		if err != nil {
			return err
		}
		if message.Method != s.ExpectMethod || message.Result != nil || message.Error != nil {
			return errors.New("The incoming method did not match.")
		}
		if s.ExpectParams != nil && !sameJSON(s.ExpectParams, message.Params) {
			return errors.New("The incoming parameters did not match.")
		}
		// A notification leaves the most recent request available for its reply.
		if message.ID != nil {
			p.incomingID = message.ID
		}
		switch message.Method {
		case "session/new":
			p.reports, p.cwd = !p.manualReports && asksForStartReport(message.Params), sessionDirectory(message.Params)
		case "session/prompt":
			if p.reports {
				return p.writeStartReport(message.Params)
			}
		}
	case s.WriteFrame != nil:
		return p.write(s.WriteFrame, s.ReplyToLastRequest)
	case s.ExpectResponse != nil:
		message, err := p.read()
		if err != nil {
			return err
		}
		if p.outgoingID == nil || !sameJSON(p.outgoingID, message.ID) {
			return errors.New("The incoming response identifier did not match.")
		}
		if message.HasMethod || message.Error != nil || !sameJSON(s.ExpectResponse, message.Result) {
			return errors.New("The incoming response result did not match.")
		}
		p.outgoingID = nil
	case s.WaitFile != "":
		return waitForFile(s.WaitFile)
	case s.MarkFile != "":
		if os.WriteFile(s.MarkFile, nil, 0o600) != nil {
			return errors.New("Could not write the step marker.")
		}
	case s.SpawnChild != "":
		return p.spawn(s.SpawnChild)
	case s.Exit != nil:
		if *s.Exit < 0 || *s.Exit > 255 {
			return errors.New("The exit status must be between 0 and 255.")
		}
	case s.CloseOutput:
		// The reader then sees the end of the output while the agent still runs.
		if os.Stdout.Close() != nil {
			return errors.New("Could not close the output.")
		}
	}
	return nil
}

func (p *player) read() (frame, error) {
	// Some scenarios send large frames to exercise backpressure.
	line, err := p.input.ReadBytes('\n')
	if err != nil {
		return frame{}, errors.New("Could not read a complete input frame.")
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(line, &fields) != nil {
		return frame{}, errors.New("The input is not a valid protocol frame.")
	}
	method := fields["method"]
	message := frame{
		ID:        fields["id"],
		HasMethod: method != nil,
		Params:    fields["params"],
		Result:    fields["result"],
		Error:     fields["error"],
	}
	var version string
	if json.Unmarshal(fields["jsonrpc"], &version) != nil || version != "2.0" ||
		(message.HasMethod && json.Unmarshal(method, &message.Method) != nil) ||
		(message.ID != nil && !validID(message.ID)) {
		return frame{}, errors.New("The input is not a valid protocol frame.")
	}
	return message, nil
}

func (p *player) write(data json.RawMessage, reply bool) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields == nil {
		return errors.New("The output frame must be an object.")
	}
	if reply {
		if p.incomingID == nil || fields["method"] != nil {
			return errors.New("The reply requires a previous incoming request.")
		}
		fields["id"] = p.incomingID
		encoded, err := json.Marshal(fields)
		if err != nil {
			return errors.New("Could not encode the reply frame.")
		}
		data = encoded
	}
	// Compact the original bytes to keep streamed update headers ahead of text.
	var line bytes.Buffer
	if json.Compact(&line, data) != nil {
		return errors.New("Could not encode the output frame.")
	}
	line.WriteByte('\n')
	if _, err := os.Stdout.Write(line.Bytes()); err != nil {
		return errors.New("Could not write the output frame.")
	}
	if fields["method"] != nil && validID(fields["id"]) {
		p.outgoingID = fields["id"]
	}
	return nil
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 {
		return false
	}
	first := id[0]
	return first == '"' || first == '-' || (first >= '0' && first <= '9')
}

// sameJSON reports whether the received JSON equals the expected JSON. In the expected JSON, an
// object whose only member is "$match" stands for any string that its regular expression matches
// as a whole. A scenario uses it for a value that the client chooses at random, such as the folder
// of a keeper's tools socket.
func sameJSON(expected, received json.RawMessage) bool {
	var a, b any
	expectedDecoder := json.NewDecoder(bytes.NewReader(expected))
	receivedDecoder := json.NewDecoder(bytes.NewReader(received))
	expectedDecoder.UseNumber()
	receivedDecoder.UseNumber()
	return expectedDecoder.Decode(&a) == nil && receivedDecoder.Decode(&b) == nil && matchJSON(a, b)
}

func matchJSON(expected, received any) bool {
	switch want := expected.(type) {
	case map[string]any:
		if pattern, ok := want["$match"].(string); ok && len(want) == 1 {
			got, ok := received.(string)
			if !ok {
				return false
			}
			match, err := regexp.Compile(`\A(?:` + pattern + `)\z`)
			return err == nil && match.MatchString(got)
		}
		got, ok := received.(map[string]any)
		if !ok || len(got) != len(want) {
			return false
		}
		for key, value := range want {
			other, present := got[key]
			if !present || !matchJSON(value, other) {
				return false
			}
		}
		return true
	case []any:
		got, ok := received.([]any)
		if !ok || len(got) != len(want) {
			return false
		}
		for index := range want {
			if !matchJSON(want[index], got[index]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(expected, received)
	}
}

func waitForFile(path string) error {
	for {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return errors.New("Could not check the release file.")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (p *player) spawn(marker string) error {
	if p.spawned {
		return errors.New("The scenario can start only one child.")
	}
	executable, err := os.Executable()
	if err != nil {
		return errors.New("Could not locate the scripted agent executable.")
	}

	// The child's readiness goes through a private pipe. The child stays alive
	// after adapter exit so the caller can prove that it stops the whole group.
	cmd := exec.Command(executable, "--child", marker)
	cmd.Env = []string{}
	ready, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("Could not open the child readiness pipe.")
	}
	if cmd.Start() != nil {
		return errors.New("Could not start the scripted child.")
	}
	var ack [1]byte
	if _, err := io.ReadFull(ready, ack[:]); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return errors.New("The scripted child could not write its identity marker.")
	}
	p.spawned = true
	go func() { _ = cmd.Wait() }()
	return nil
}

func runChild(marker string) error {
	// Closing the readiness reader must leave the child available for group tests.
	signal.Ignore(syscall.SIGPIPE)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, os.Interrupt)
	defer signal.Stop(stop)

	pid := os.Getpid()
	group, err := syscall.Getpgid(pid)
	if err != nil {
		return errors.New("Could not read the child process group.")
	}
	identity := fmt.Appendf(nil, "{\"pid\":%d,\"pgid\":%d}\n", pid, group)
	if os.WriteFile(marker, identity, 0o600) != nil {
		return errors.New("Could not write the child identity marker.")
	}
	_, _ = io.WriteString(os.Stdout, "1")
	<-stop
	return nil
}

func asksForStartReport(params json.RawMessage) bool {
	var request struct {
		Meta struct {
			ClaudeCode struct {
				Filters []struct {
					Type    string `json:"type"`
					Subtype string `json:"subtype"`
				} `json:"emitRawSDKMessages"`
			} `json:"claudeCode"`
		} `json:"_meta"`
	}
	if json.Unmarshal(params, &request) != nil {
		return false
	}
	for _, filter := range request.Meta.ClaudeCode.Filters {
		if filter.Type == "system" && filter.Subtype == "init" {
			return true
		}
	}
	return false
}

func sessionDirectory(params json.RawMessage) string {
	var request struct {
		CWD string `json:"cwd"`
	}
	_ = json.Unmarshal(params, &request)
	return request.CWD
}

func (p *player) writeStartReport(params json.RawMessage) error {
	var prompt struct {
		SessionID string `json:"sessionId"`
	}
	if json.Unmarshal(params, &prompt) != nil {
		return errors.New("The prompt parameters are not an object.")
	}
	var report startReport
	report.Version, report.Method = "2.0", "_claude/sdkMessage"
	report.Params.SessionID = prompt.SessionID
	message := &report.Params.Message
	message.Type, message.Subtype, message.CWD = "system", "init", p.cwd
	message.MCPServers, message.Plugins, message.Skills = []json.RawMessage{}, []json.RawMessage{}, []string{}
	data, err := json.Marshal(report)
	if err != nil {
		return errors.New("Could not encode the start report.")
	}
	return p.write(data, false)
}
