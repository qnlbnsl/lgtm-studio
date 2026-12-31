package agents

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestHelperLaunchPolicy(t *testing.T) {
	t.Parallel()
	for _, chat := range []bool{false, true} {
		var config struct {
			Agents, Features map[string]bool
			Updates          *bool `json:"check_for_update_on_startup"`
		}
		if err := json.Unmarshal([]byte(codexLaunchConfig(nil, chat)), &config); err != nil {
			t.Fatal(err)
		}
		if config.Updates == nil || *config.Updates {
			t.Error("Codex can ask for an update at startup.")
		}
		for _, key := range []string{"multi_agent", "multi_agent_v2", "multi_agent_v2_dynamic_tools"} {
			if on, set := config.Features[key]; !set || on {
				t.Errorf("Codex lacks an explicit denial for %s", key)
			}
		}
		if on, set := config.Agents["enabled"]; !set || on {
			t.Error("Codex can select a helper version from model metadata")
		}
		if _, set := config.Features["shell_tool"]; set != chat {
			t.Error("changed Codex shell policy")
		}
		s := &acpSession{harness: claudeHarness, setup: acpSessionSetup{UserSettings: true, globalChat: chat}}
		opts := s.sessionParams("/checkout").(map[string]any)["_meta"].(map[string]any)["claudeCode"].(map[string]any)["options"].(map[string]any)
		deny, _ := opts["disallowedTools"].([]string)
		checkHelperDenials(t, deny)
		if _, set := opts["tools"]; set != chat {
			t.Error("changed Claude Code worker tools")
		}
	}
}

func checkHelperDenials(t *testing.T, deny []string) {
	t.Helper()
	for _, tool := range []string{"Agent", "Task", "Workflow", "TeamCreate", "SendMessage"} {
		if !slices.Contains(deny, tool) {
			t.Errorf("missing denial of %s", tool)
		}
	}
	if slices.Contains(deny, "Bash") || slices.Contains(deny, "Skill") {
		t.Error("ordinary tools were disabled")
	}
}

func TestHelperOpenCodeLaunch(t *testing.T) {
	// The fake executable only prints the launch configuration.
	dir := t.TempDir()
	program := filepath.Join(dir, "capture")
	file := filepath.Join(dir, "config")
	t.Setenv("CAPTURE", file)
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s' \"$OPENCODE_CONFIG_CONTENT\" > \"$CAPTURE\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if OpenCodeMain(t.Context(), program, "unused", "local-test/model", "8192", "") != 0 {
		t.Fatal("launch failed")
	}
	data, err := os.ReadFile(file)
	var config struct {
		Depth      *int `json:"subagent_depth"`
		Permission map[string]any
	}
	if err != nil || json.Unmarshal(data, &config) != nil || config.Depth == nil || *config.Depth != 0 || config.Permission["task"] != "deny" || config.Permission["*"] != "ask" {
		t.Fatalf("unexpected OpenCode policy %s", data)
	}
}

func TestHelperToolRecord(t *testing.T) {
	t.Parallel()
	for _, start := range []string{
		`"_meta":{"claudeCode":{"toolName":"Agent"}},"toolCallId":"helper","sessionUpdate":"tool_call","title":"Look","kind":"think","status":"pending"`,
		`"sessionUpdate":"tool_call","toolCallId":"helper","title":"spawnAgent","kind":"other","status":"in_progress","rawInput":{"senderThreadId":"parent","receiverThreadIds":[]}`,
		`"sessionUpdate":"tool_call","toolCallId":"helper","title":"task","kind":"think","status":"pending"`,
	} {
		script := toolUpdateFrame(start) + toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"helper","title":"Look","status":"completed"`)
		revisions, _ := toolRows(t, runToolFrames(t, "secret", script))
		if len(revisions) < 2 || revisions[len(revisions)-1].GetTitle() != "Built-in helper request" {
			t.Errorf("lost helper in %v", revisions)
		}
	}
	script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"shell","title":"task","kind":"execute","status":"completed"`)
	revisions, _ := toolRows(t, runToolFrames(t, "secret", script))
	if revisions[0].GetTitle() != "task" {
		t.Error("a shell command was mistaken for a helper")
	}
}

func TestHelperTerminalRecord(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	f.append(t, `{"type":"user","uuid":"prompt","message":{"content":"Check the transcript."}}
{"type":"assistant","uuid":"tools","message":{"content":[{"type":"tool_use","id":"child","name":"Task","input":{}}]}}`)
	f.pollTranscript()
	for _, event := range f.events {
		if event.GetThreadOutput().GetTool().GetTitle() == "Built-in helper request" {
			return
		}
	}
	t.Error("missing terminal helper record")
}

func TestHelperGuide(t *testing.T) {
	t.Parallel()
	for _, tools := range [][]string{{"post"}, {"start_worker", "post"}} {
		guide := ToolGuide(&linkv1.StartAgent{Tools: tools, ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER}, "")
		if !strings.Contains(guide, "For help,") || strings.Contains(guide, "start_worker") != slices.Contains(tools, "start_worker") {
			t.Error("the guide must describe only the permitted way to get help")
		}
	}
}

func TestHelperManagedSkill(t *testing.T) {
	t.Parallel()
	const header = "---\nname: check\ndescription: Reviews a change.\n"
	const end = "---\nReview."
	const loose = "---\nname: check\ndescription: Use when: the owner asks\n"
	for _, test := range []struct {
		name, text, remove string
	}{
		{"Bold", header + "---\n**Read this first.** Review the change.", ""},
		{"Fence", header + "---\n```go\nx := 1\n```\n", ""},
		{"Colon", loose + end, ""},
		{"CRLF", "\uFEFF---\r\nname: check\r\ncontext: fork\r\n---\r\n**Review.**\r\n", "context: fork\r\n"},
		{"MixedBreaks", "---\nname: check\ndescription: Reviews.\rcontext: fork\n" + end, "context: fork\n"},
		{"NoHeader", "Review.\n---\ncontext: fork\n---\n", ""},
		{"Unclosed", header + "context: fork\n", ""},
		{"Fork", header + "context: fork\n" + end + "\ncontext: fork\n", "context: fork\n"},
		{"Quoted", header + "'context': 'fork' # helper\n" + end, "'context': 'fork' # helper\n"},
		{"LooseFork", loose + "context: \"fork\" # helper\n" + end, "context: \"fork\" # helper\n"},
		{"Nested", loose + "example:\n  context: fork\n" + end, ""},
		{"Inline", header + "context: inline\n" + end, ""},
		{"KeepComment", header + "context: fork\n  # Keep this note.\n" + end, "context: fork\n"},
		{"NotScalar", header + "context: [fork]\n" + end, ""},
		{"Multiline", header + "context: |-\n  fork\n" + end, "context: |-\n  fork\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			r, _ := newSignInRunner(t, nil)
			checkSkillInstallation(t, r, test.text, strings.Replace(test.text, test.remove, "", 1), nil)
		})
	}
}

func TestHelperManagedSkillResume(t *testing.T) {
	t.Parallel()
	r, _ := newSignInRunner(t, nil)
	const original = "---\nname: check\ndescription: Reviews.\n---\nReview."
	checkSkillInstallation(t, r, original, original, nil)
	session := acpFixtureSession
	const updated = "---\nname: check\ndescription: Reviews.\ncontext: fork\n---\n**Review.**"
	checkSkillInstallation(t, r, updated, strings.Replace(updated, "context: fork\n", "", 1), &session)
}

func checkSkillInstallation(t *testing.T, r *Runner, text, want string, resume *string) {
	t.Helper()
	const path = "skills/check/SKILL.md"
	files := []*linkv1.AgentFile{{Path: path, Content: []byte(text)}}
	r.opts.StartFiles = &startFilesDouble{pages: onePage(files...)}
	request := filesStart(claudeHarness, files)
	request.ResumeSessionId = resume
	l := &lead{agent: signInTestAgent, id: signInTestStart, run: runnerRun}
	if reason := r.prepareSignIn(t.Context(), l, request); reason != startPrepared {
		t.Fatalf("preparing the skill failed with %v", reason)
	}
	got, err := os.ReadFile(filepath.Join(l.signIn.Home, path))
	if err != nil || string(got) != want {
		t.Errorf("installed skill = %q, %v, want %q", got, err, want)
	}
	if string(files[0].Content) != text || !slices.Equal(l.signIn.AppliedFilesSHA256, request.FilesSha256) {
		t.Error("the runner changed the source file or its receipt")
	}
}

func TestHelperConfirmedStart(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{
		{`"title":"spawnAgent","kind":"other"`, `"rawInput":{"receiverThreadIds":["child"]}`},
		{`"title":"task","kind":"think"`, `"rawOutput":{"metadata":{"parentSessionId":"` + outputSession + `","sessionId":"child"}}`},
	} {
		script := toolUpdateFrame(`"sessionUpdate":"tool_call","toolCallId":"child","status":"in_progress",`+pair[0]) + toolUpdateFrame(`"sessionUpdate":"tool_call_update","toolCallId":"child","status":"completed",`+pair[1])
		revisions, _ := toolRows(t, runToolFrames(t, "secret", script))
		if revisions[len(revisions)-1].GetTitle() != "Built-in helper started" {
			t.Errorf("no confirmation in %v", revisions)
		}
	}
}

func TestHelperNativeStartHook(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt":"Check the transcript."`)
	h := new(nativeHookState)
	h.apply(t.Context(), f.nativeSession, []byte(`{"session_id":"fixture","hook_event_name":"SubagentStart","agent_id":"child","agent_type":"Explore"}`), nil, time.Now())
	for _, event := range f.events {
		if event.GetThreadOutput().GetTool().GetTitle() == "Built-in helper started" {
			return
		}
	}
	t.Error("missing helper start hook record")
}

func TestHelperTaskNotification(t *testing.T) {
	t.Parallel()
	for _, test := range []struct{ task, want string }{
		{"local_agent", "Built-in helper started"},
		{"local_workflow", "Built-in workflow started"},
		{"local_bash", ""},
	} {
		frame := `{"jsonrpc":"2.0","method":"_claude/sdkMessage","params":{"sessionId":"parent","message":{"type":"system","subtype":"task_started","task_type":"` + test.task + `","prompt":"private"}}}` + "\n"
		pending := &acpPending{turn: make(chan linkv1.TurnOutcome), proved: true}
		control, err := readACPControl(t.Context(), bufio.NewReader(strings.NewReader(frame)), acpSDKMessageMethod, pending)
		if err != nil || control.startReport.taskTitle != test.want {
			t.Errorf("task %s produced %q, error %v", test.task, control.startReport.taskTitle, err)
		}
	}
}
