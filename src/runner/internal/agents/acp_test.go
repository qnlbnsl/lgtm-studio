package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	acpFixtureSession = "fixture-session"
	acpFixtureGoal    = "  Read the local café fixture.\nKeep these spaces.  "
	acpFixturePrivate = "planted-fixture-value"
)

func TestSprint5SessionSetup(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		level linkv1.PermissionLevel
		mode  string
	}{
		{linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, "plan"},
		{linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE, "default"},
		{linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING, "acceptEdits"},
		{linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, "auto"},
		{linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, "bypassPermissions"},
	} {
		t.Run("mode_"+tc.mode, func(t *testing.T) {
			t.Parallel()
			initial := "default"
			if tc.mode == initial {
				initial = "plan"
			}
			script := acpScript{}.open(acpFixtureConfig(initial, "local", "medium"))
			script = script.config("mode", tc.mode, acpFixtureConfig(tc.mode, "local", "medium"))
			script = script.turn(acpFixtureGoal).mark("goal-read").reply(acpFields{"stopReason": "end_turn"})
			f := build.start(t, script)
			start := f.command(tc.level)
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			choices, err := session.configure(f.ctx, start)
			requireACPChoices(t, choices, err, tc.mode, "local", "medium")
			requireACPMethods(t, f.wire, "initialize", "session/new", "session/set_config_option")
			outcome := requireACPPrompt(t, f, session, start.Goal, OutputOptions{})
			requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.requireMarker(t, "goal-read")
			f.requireSetup(t)
			requireACPMethods(t, f.wire, "initialize", "session/new", "session/set_config_option", "session/prompt")
		})
	}

	t.Run("effort_without_model", func(t *testing.T) {
		t.Parallel()
		script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
			config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
			config("effort", "low", acpFixtureConfig("auto", "local", "low")).
			turn(acpFixtureGoal).reply(acpFields{"stopReason": "end_turn"})
		f := build.start(t, script)
		start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
		start.EffortId = proto.String("low")
		session, err := openSession(f.ctx, f.guard, f.dir)
		requireACPSession(t, session, err)
		choices, err := session.configure(f.ctx, start)
		requireACPChoices(t, choices, err, "auto", "local", "low")
		requireACPMethods(t, f.wire, "initialize", "session/new", "session/set_config_option", "session/set_config_option")
		outcome := requireACPPrompt(t, f, session, start.Goal, OutputOptions{})
		requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})

	t.Run("unpublished_refusal", func(t *testing.T) {
		t.Parallel()
		// No link or outbox receives this description. The starts below represent
		// commands already admitted against the previous applied description.
		refusal := acpScript{}.initialize().expect("session/new", nil).failure(-32603)
		desc, err := build.describe(t, refusal, nil, "fixture").run()
		t.Run("description_not_applied", func(t *testing.T) {
			t.Parallel()
			requireDescriptionFailure(t, desc, err, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
		})

		t.Run("choices_still_offered", func(t *testing.T) {
			t.Parallel()
			// A model reply introduces high effort. The effort reply resets the
			// mode. The next frame must restore the mode before the goal.
			script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
				config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
				config("model", "remote", acpFixtureConfig("auto", "remote", "medium")).
				config("effort", "high", acpFixtureConfig("default", "remote", "high")).
				config("mode", "auto", acpFixtureConfig("auto", "remote", "high")).
				turn(acpFixtureGoal).reply(acpFields{"stopReason": "end_turn"})
			f := build.start(t, script)
			start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
			start.ModelId, start.EffortId = proto.String("remote"), proto.String("high")
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			choices, err := session.configure(f.ctx, start)
			requireACPChoices(t, choices, err, "auto", "remote", "high")
			outcome := requireACPPrompt(t, f, session, start.Goal, OutputOptions{})
			requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		})

		t.Run("model_disappeared", func(t *testing.T) {
			t.Parallel()
			script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
				config("mode", "auto", acpFixtureConfig("auto", "local", "medium"))
			f := build.start(t, script)
			start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
			start.ModelId = proto.String("withdrawn")
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			_, err = session.configure(f.ctx, start)
			requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
			var detail acpDiagnostic
			if !errors.As(err, &detail) || detail.message != "The live session did not offer the requested model." {
				t.Fatalf("unexpected choice diagnostic %q", detail.message)
			}
			f.requireNoGoal(t)
			requireACPNoSelection(t, f.wire, "model")
		})

		t.Run("effort_disappeared_on_model_switch", func(t *testing.T) {
			t.Parallel()
			script := acpScript{}.open(acpFixtureConfig("default", "remote", "medium")).
				config("mode", "auto", acpFixtureConfig("auto", "remote", "medium")).
				config("model", "local", acpFixtureConfig("auto", "local", "medium"))
			f := build.start(t, script)
			start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
			start.ModelId, start.EffortId = proto.String("local"), proto.String("high")
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			_, err = session.configure(f.ctx, start)
			requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
			var detail acpDiagnostic
			if !errors.As(err, &detail) || detail.message != "The live session did not offer the requested effort level." {
				t.Fatalf("unexpected choice diagnostic %q", detail.message)
			}
			f.requireNoGoal(t)
			requireACPNoSelection(t, f.wire, "effort")
		})
	})

	t.Run("mismatched_reply_and_unapplied_mode", func(t *testing.T) {
		t.Parallel()
		script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
			expect("session/set_config_option", acpSelection("mode", "auto")).
			frame(acpFields{"id": "unsolicited-config-id", "result": acpConfigResult(acpFixtureConfig("auto", "local", "medium"))}).
			reply(acpConfigResult(acpFixtureConfig("default", "local", "medium")))
		f := build.start(t, script)
		session, err := openSession(f.ctx, f.guard, f.dir)
		requireACPSession(t, session, err)
		_, err = session.configure(f.ctx, f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW))
		requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
		var detail acpDiagnostic
		if !errors.As(err, &detail) || detail.message != "The harness did not confirm the requested permission level." {
			t.Fatalf("unexpected choice diagnostic %q", detail.message)
		}
		f.requireNoGoal(t)
	})

	t.Run("setup_sign_in_refusal", func(t *testing.T) {
		t.Parallel()
		f := build.start(t, acpScript{}.initialize().expect("session/new", nil).failure(-32000))
		session, err := openSession(f.ctx, f.guard, f.dir)
		if err == nil && session != nil {
			_, err = session.configure(f.ctx, f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW))
		}
		requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT)
		f.requireNoGoal(t)
	})

	for _, beforeSession := range []bool{true, false} {
		name := "checkout_replaced_before_goal"
		if beforeSession {
			name = "checkout_replaced_after_launch"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			script := acpScript{}.mark("adapter-running").open(acpFixtureConfig("default", "local", "medium")).
				config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
				turn(acpFixtureGoal).mark("goal-read").reply(acpFields{"stopReason": "end_turn"})
			f := build.start(t, script)
			f.requireMarker(t, "adapter-running")
			replace := func() {
				t.Helper()
				if err := os.Rename(f.dir.Name(), filepath.Join(f.root, "held")); err != nil {
					t.Fatal("could not move the held checkout")
				}
				if err := os.Mkdir(f.dir.Name(), 0o700); err != nil {
					t.Fatal("could not make the substitute checkout")
				}
			}
			if beforeSession {
				replace()
			}
			session, err := openSession(f.ctx, f.guard, f.dir)
			if err == nil && session != nil {
				start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
				var choices sessionChoices
				choices, err = session.configure(f.ctx, start)
				if !beforeSession {
					requireACPChoices(t, choices, err, "auto", "local", "medium")
					replace()
				}
				if err == nil {
					_, err = session.prompt(f.ctx, start.Goal, OutputOptions{})
				}
			}
			requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
			f.requireNoGoal(t)
		})
	}

	t.Run("terminal", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			result  acpFields
			failure int
			want    linkv1.TurnOutcome
		}{
			{"exhausted_usage", acpTerminal("limit"), 0, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT},
			{"output_token_ceiling", acpTerminal("limit", "new_session"), 0, linkv1.TurnOutcome_TURN_OUTCOME_FAILED},
			{"rate_limit", acpTerminal("limit", "retry"), 0, linkv1.TurnOutcome_TURN_OUTCOME_FAILED},
			{"other_terminal_error", acpTerminal("request"), 0, linkv1.TurnOutcome_TURN_OUTCOME_FAILED},
			{"limit_without_an_actions_array", acpFields{
				"stopReason": "end_turn", "_meta": acpFailureMeta("error", "limit", nil),
			}, 0, linkv1.TurnOutcome_TURN_OUTCOME_FAILED},
			{"authentication_required", nil, -32000, linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT},
			{"free_form_limit_text", nil, -32603, linkv1.TurnOutcome_TURN_OUTCOME_FAILED},
			{"normal_cancellation", acpFields{"stopReason": "cancelled"}, 0, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED},
			{"normal_refusal", acpFields{"stopReason": "refusal"}, 0, linkv1.TurnOutcome_TURN_OUTCOME_REFUSED},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				script := acpAutoScript().turn(acpFixtureGoal).
					frame(acpFields{"id": "stale-turn", "result": acpFields{"stopReason": "end_turn"}})
				if tc.failure != 0 {
					script = script.failure(tc.failure)
				} else {
					script = script.reply(tc.result)
				}
				f := build.start(t, script)
				session := f.autoSession(t)
				outcome := requireACPPrompt(t, f, session, acpFixtureGoal, OutputOptions{})
				requireACPOutcome(t, f.ctx, outcome, tc.want)
			})
		}

		t.Run("warning_is_not_terminal", func(t *testing.T) {
			t.Parallel()
			script := acpAutoScript().turn(acpFixtureGoal).frame(acpFields{
				"method": "session/update",
				"params": acpFields{"sessionId": acpFixtureSession, "update": acpFields{
					"sessionUpdate": "session_info_update",
					"_meta":         acpFailureMeta("warning", "limit", []string{}),
				}},
			}).frame(acpFields{
				"id": "unsupported-1", "method": "fs/read_text_file",
				"params": acpFields{"sessionId": acpFixtureSession, "path": acpFixturePrivate},
			}).wait("terminal-release").reply(acpFields{"stopReason": "end_turn"})
			f := build.start(t, script)
			session := f.autoSession(t)
			outcome := requireACPPrompt(t, f, session, acpFixtureGoal, OutputOptions{})
			f.requireUnsupported(t, "unsupported-1")
			select {
			case <-outcome:
				t.Fatal("a warning ended the turn before the agent's matched terminal reply")
			default:
			}
			f.release(t, "terminal-release")
			requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		})
	})
}

func TestSprint5PermissionRefusal(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name    string
		options []acpFields
		choice  string
		title   string
	}{
		{"first_reject_once", []acpFields{
			acpPermissionOption("allow", "allow_once"), acpPermissionOption("always-deny", "reject_always"),
			acpPermissionOption("deny-first", "reject_once"), acpPermissionOption("deny-last", "reject_once"),
		}, "deny-first", acpFixturePrivate},
		{"no_reject_once", []acpFields{
			acpPermissionOption("allow", "allow_once"), acpPermissionOption("always-deny", "reject_always"),
		}, "", acpFixturePrivate},
		{"without_title", []acpFields{acpPermissionOption("deny", "reject_once")}, "deny", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			script := acpAutoScript().turn(acpFixtureGoal).frame(acpFields{
				"method": "session/update",
				"params": json.RawMessage(`{"sessionId":"a-different-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Wrong session."}}}`),
			}).permission(73, tc.title, tc.options).
				permissionReply(tc.choice).mark("permission-reply").
				reply(acpFields{"stopReason": "end_turn"})
			f := build.start(t, script)
			session := f.autoSession(t)
			recorded := new(outputEventRecorder)
			outcome := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))
			f.requirePermissionReply(t, "73", tc.choice)
			requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.requireMarker(t, "permission-reply")
			requireACPPermissionNote(t, recorded, tc.title != "")
		})
	}

	// An allowed call of the start's own tool server leaves no note, as on Claude Code, where the
	// adapter marks the server in the request. Before issue 2399 the runner allowed the call and
	// still wrote the note "permission refused".
	t.Run("allowed_tool_leaves_no_note", func(t *testing.T) {
		t.Parallel()
		script := acpAutoScript().turn(acpFixtureGoal).frame(acpFields{"id": 74, "method": "session/request_permission", "params": acpFields{
			"sessionId": acpFixtureSession, "toolCall": acpFields{"toolCallId": "call-a", "title": "architecture_overview",
				"_meta": acpFields{"claudeCode": acpFields{"mcpServer": acpFields{"name": "lgtm"}}}},
			"options": []acpFields{acpPermissionOption("allow", "allow_once"), acpPermissionOption("deny", "reject_once")},
		}}).permissionReply("allow").mark("permission-reply").reply(acpFields{"stopReason": "end_turn"})
		f := build.start(t, script)
		session := f.autoSession(t)
		session.setup.Tools = &acpToolServer{Command: "lgtm-tools"}
		session.setup.toolNames = architectureToolNames
		recorded := new(outputEventRecorder)
		outcome := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))
		f.requirePermissionReply(t, "74", "allow")
		requireACPOutcome(t, f.ctx, outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.requireMarker(t, "permission-reply")
		for _, event := range recorded.snapshot() {
			if event.GetThreadOutput().GetNote() != nil {
				t.Fatalf("an allowed call left the note %v", event.GetThreadOutput().GetNote())
			}
		}
	})

	t.Run("cancelled_turn_retires_request_and_reuses_session", func(t *testing.T) {
		t.Parallel()
		const nextPrompt = "Second prompt in the same session."
		script := acpAutoScript().turn(acpFixtureGoal).mark("first-goal").
			expect("session/cancel", acpFields{"sessionId": acpFixtureSession}).
			permission("retired-permission", acpFixturePrivate, []acpFields{acpPermissionOption("deny", "reject_once")}).
			permissionReply("").mark("permission-reply").reply(acpFields{"stopReason": "cancelled"}).
			turn(nextPrompt).mark("second-goal").reply(acpFields{"stopReason": "end_turn"})
		f := build.start(t, script)
		session := f.autoSession(t)
		recorded := new(outputEventRecorder)
		output := acpPermissionOutput(recorded)
		terminal := requireACPPrompt(t, f, session, acpFixtureGoal, output)
		f.requireMarker(t, "first-goal")
		if err := session.cancel(f.ctx); err != nil {
			t.Fatal("the active session did not write cancellation")
		}
		f.requirePermissionReply(t, `"retired-permission"`, "")
		requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		f.requireMarker(t, "permission-reply")
		output.Turn++
		terminal = requireACPPrompt(t, f, session, nextPrompt, output)
		requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.requireMarker(t, "second-goal")
		// The cancellation answered the request, and the runner refused nothing by itself, so the
		// thread gets no note "permission refused" (issue 2399).
		for _, event := range recorded.snapshot() {
			if event.GetThreadOutput().GetNote() != nil {
				t.Fatalf("a request that the cancellation answered left the note %v", event.GetThreadOutput().GetNote())
			}
		}
		requireACPMethods(t, f.wire, "initialize", "session/new", "session/set_config_option", "session/prompt", "session/cancel", "session/prompt")
	})
}

type acpFields map[string]any

type acpStep struct {
	Method   string    `json:"expect_method,omitempty"`
	Params   acpFields `json:"expect_params,omitempty"`
	Frame    acpFields `json:"write_frame,omitempty"`
	Reply    bool      `json:"reply_to_last_request,omitempty"`
	Response acpFields `json:"expect_response,omitempty"`
	Mark     string    `json:"mark_file,omitempty"`
	Wait     string    `json:"wait_file,omitempty"`
	// Close closes the scripted agent's output while the agent keeps running.
	Close bool `json:"close_output,omitempty"`
}

type acpScript []acpStep

func (s acpScript) expect(method string, params acpFields) acpScript {
	return append(s, acpStep{Method: method, Params: params})
}

func (s acpScript) frame(frame acpFields) acpScript {
	frame["jsonrpc"] = "2.0"
	return append(s, acpStep{Frame: frame})
}

func (s acpScript) reply(result acpFields) acpScript {
	return append(s, acpStep{Frame: acpFields{"jsonrpc": "2.0", "result": result}, Reply: true})
}

func (s acpScript) failure(code int) acpScript {
	return append(s, acpStep{Frame: acpFields{"jsonrpc": "2.0", "error": acpFields{
		"code": code, "message": "Usage limit reached. " + acpFixturePrivate,
	}}, Reply: true})
}

func (s acpScript) mark(name string) acpScript {
	return append(s, acpStep{Mark: name})
}

func (s acpScript) wait(name string) acpScript {
	return append(s, acpStep{Wait: name})
}

// closeOutput ends the adapter's output. The agent keeps running until a later step.
func (s acpScript) closeOutput() acpScript {
	return append(s, acpStep{Close: true})
}

func (s acpScript) initialize() acpScript {
	return s.initializeVersion("fixture")
}

func (s acpScript) initializeVersion(version string) acpScript {
	return s.expect("initialize", nil).reply(acpFields{
		"protocolVersion": 1, "agentInfo": acpFields{"name": "scripted-agent", "version": version},
		"_meta": acpFields{"jetbrains": acpFields{"air": acpFields{
			"version": 1, "capabilities": []string{"sessionFailure"},
		}}},
	})
}

func (s acpScript) open(config []acpFields) acpScript {
	return s.initialize().expect("session/new", nil).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": config})
}

func (s acpScript) config(id, value string, config []acpFields) acpScript {
	return s.expect("session/set_config_option", acpSelection(id, value)).reply(acpConfigResult(config))
}

func (s acpScript) turn(text string) acpScript {
	return s.expect("session/prompt", acpFields{"sessionId": acpFixtureSession,
		"prompt": []acpFields{{"type": "text", "text": text}},
	})
}

func (s acpScript) permission(id any, title string, options []acpFields) acpScript {
	tool := acpFields{"toolCallId": "fixture-tool"}
	if title != "" {
		tool["title"] = title
	}
	return s.frame(acpFields{"id": id, "method": "session/request_permission", "params": acpFields{
		"sessionId": acpFixtureSession, "toolCall": tool, "options": options,
	}})
}

func (s acpScript) permissionReply(choice string) acpScript {
	outcome := acpFields{"outcome": "cancelled"}
	if choice != "" {
		outcome = acpFields{"outcome": "selected", "optionId": choice}
	}
	return append(s, acpStep{Response: acpFields{"outcome": outcome}})
}

func acpAutoScript() acpScript {
	return acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
		config("mode", "auto", acpFixtureConfig("auto", "local", "medium"))
}

func acpFixtureConfig(mode, model, effort string) []acpFields {
	efforts := []acpFields{acpChoice("medium", "Medium"), acpChoice("low", "Low")}
	if model == "remote" {
		efforts = []acpFields{acpChoice("medium", "Medium"), acpChoice("high", "High")}
	}
	return []acpFields{
		acpSelect("mode", "mode", mode, acpChoice("default", "Ask"), acpChoice("acceptEdits", "Edit"),
			acpChoice("plan", "Plan"), acpChoice("auto", "Auto"), acpChoice("bypassPermissions", "Full access")),
		acpSelect("model", "model", model, acpChoice("remote", "Remote"), acpChoice("local", "Local")),
		acpSelect("effort", "thought_level", effort, efforts...),
	}
}

func acpChoice(id, name string) acpFields {
	return acpFields{"value": id, "name": name}
}

func acpSelect(id, category, current string, choices ...acpFields) acpFields {
	return acpFields{"id": id, "category": category, "name": id, "type": "select", "currentValue": current, "options": choices}
}

func acpSelection(id, value string) acpFields {
	return acpFields{"sessionId": acpFixtureSession, "configId": id, "value": value}
}

func acpConfigResult(config []acpFields) acpFields {
	return acpFields{"configOptions": config}
}

func acpPermissionOption(id, kind string) acpFields {
	return acpFields{"optionId": id, "name": id, "kind": kind}
}

func acpTerminal(category string, actions ...string) acpFields {
	return acpFields{"stopReason": "end_turn", "_meta": acpFailureMeta("error", category, append([]string{}, actions...))}
}

func acpFailureMeta(severity, category string, actions []string) acpFields {
	return acpFields{"jetbrains": acpFields{"air": acpFields{
		"version": 1, "sessionFailure": acpFields{
			"id": "fixture-turn:error", "revision": 1, "severity": severity, "category": category,
			"title": "Usage limit reached. " + acpFixturePrivate, "actions": actions,
		},
	}}}
}

type acpFixtureBuild struct {
	helper, agent string
	digest        [32]byte
}

// Only the two read-only executables are shared. Each scenario, journal and
// checkout stays in its test's own folder. TestMain owns the executables
// until all parallel tests and their cleanups have finished.
var fixturePrograms func() (acpFixtureBuild, error)

func runWithFixturePrograms(m *testing.M) int {
	dir, err := os.MkdirTemp("", "runner-build-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	fixturePrograms = sync.OnceValues(func() (acpFixtureBuild, error) {
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return acpFixtureBuild{}, err
		}
		return compileFixturePrograms(root)
	})
	return m.Run()
}

func buildACPFixture(t *testing.T) acpFixtureBuild {
	t.Helper()
	build, err := fixturePrograms()
	if err != nil {
		t.Fatal(err)
	}
	return build
}

func compileFixturePrograms(root string) (acpFixtureBuild, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	build := acpFixtureBuild{helper: filepath.Join(root, "runner-guard"), agent: filepath.Join(root, "scripted-agent")}
	for _, target := range []struct{ path, pkg string }{
		{build.agent, "../../runnertest/testdata/scripted-agent"},
		{build.helper, "../../cmd/lgtm-runner"},
	} {
		cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-buildvcs=false", "-o", target.path, target.pkg)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off")
		if output, err := cmd.CombinedOutput(); err != nil {
			return acpFixtureBuild{}, fmt.Errorf("could not build %s: %w: %.600s", target.pkg, err, output)
		}
		if err := os.Chmod(target.path, 0o500); err != nil {
			return acpFixtureBuild{}, fmt.Errorf("set fixture permissions: %w", err)
		}
	}
	data, err := os.ReadFile(build.agent)
	if err != nil {
		return acpFixtureBuild{}, fmt.Errorf("read the scripted agent: %w", err)
	}
	build.digest = sha256.Sum256(data)
	return build, nil
}

type acpFixture struct {
	root  string
	ctx   context.Context
	dir   *os.File
	guard *guardProcess
	wire  *acpFixtureWire
}

func (b acpFixtureBuild) launch(t *testing.T, root, name, version string, script acpScript) adapterLaunch {
	t.Helper()
	scenario := filepath.Join(root, name)
	data, err := json.Marshal(struct {
		Steps acpScript `json:"steps"`
	}{script})
	if err != nil || os.WriteFile(scenario, data, 0o600) != nil {
		t.Fatal("could not prepare the offline protocol scenario")
	}
	return adapterLaunch{
		Program: b.agent, Args: []string{scenario}, Version: version, Members: map[string][32]byte{b.agent: b.digest},
	}
}

func (b acpFixtureBuild) start(t *testing.T, script acpScript) acpFixture {
	t.Helper()
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	dir := newClaimTestDirectory(t, filepath.Join(root, "checkout"))
	spec := guardSpec{Helper: b.helper, Directory: dir, Env: []string{"HOME=" + root},
		JournalPath: filepath.Join(root, "runner", "start.json"),
		Launch:      b.launch(t, root, "fixture-start.json", "fixture", script),
	}
	p, err := startGuard(ctx, spec)
	if err != nil || p == nil {
		t.Fatal("the private guard did not launch the scripted agent")
	}
	w := watchACPWire(p)
	t.Cleanup(func() { stopACPFixture(t, p) })
	return acpFixture{root: root, ctx: ctx, dir: dir, guard: p, wire: w}
}

func stopACPFixture(t *testing.T, p *guardProcess) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := p.Stop(); err != nil {
		t.Error("the guard did not accept fixture teardown")
	}
	_ = p.Input.Close()
	_ = p.Output.Close()
	if err := p.GroupGone(ctx); err != nil {
		t.Error("the guard did not confirm fixture teardown")
	}
}

func (f acpFixture) command(level linkv1.PermissionLevel) *linkv1.StartAgent {
	return &linkv1.StartAgent{AgentId: "fixture-agent", Harness: "claude",
		ResolvedPath: f.dir.Name(), PermissionLevel: level, Goal: acpFixtureGoal}
}

func (f acpFixture) autoSession(t *testing.T) *acpSession {
	t.Helper()
	session, err := openSession(f.ctx, f.guard, f.dir)
	requireACPSession(t, session, err)
	choices, err := session.configure(f.ctx, f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW))
	requireACPChoices(t, choices, err, "auto", "local", "medium")
	return session
}

func (f acpFixture) requireMarker(t *testing.T, name string) {
	t.Helper()
	path := filepath.Join(f.dir.Name(), name)
	if !guardFixtureWait(f.ctx, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}) {
		t.Fatal("the scripted agent did not reach its expected step")
	}
}

func (f acpFixture) release(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir.Name(), name), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted terminal reply")
	}
}

func (f acpFixture) requireNoGoal(t *testing.T) {
	t.Helper()
	for _, dir := range []string{f.dir.Name(), filepath.Join(f.root, "held")} {
		if _, err := os.Stat(filepath.Join(dir, "goal-read")); !errors.Is(err, os.ErrNotExist) {
			t.Error("a goal marker reached a checkout after a refused start")
		}
	}
	f.wire.requireNoGoal(t)
}

func (f acpFixture) requireSetup(t *testing.T) {
	t.Helper()
	requireACPHandshake(t, f.wire, f.dir.Name())
}

func (f acpFixture) requireUnsupported(t *testing.T, id string) {
	t.Helper()
	response := f.replyFrame(t, `"`+id+`"`)
	if response.Error == nil || response.Error.Code != -32601 || response.Error.Message == "" ||
		strings.Contains(response.Error.Message, acpFixturePrivate) || response.Result != nil {
		t.Fatal("the unsupported request did not receive the fixed method error")
	}
}

func (f acpFixture) requirePermissionReply(t *testing.T, id, option string) {
	t.Helper()
	response := f.replyFrame(t, id)
	var result struct {
		Outcome struct {
			Kind   string `json:"outcome"`
			Option string `json:"optionId"`
		} `json:"outcome"`
	}
	kind := "selected"
	if option == "" {
		kind = "cancelled"
	}
	if response.Error != nil || json.Unmarshal(response.Result, &result) != nil ||
		result.Outcome.Kind != kind || result.Outcome.Option != option {
		t.Fatal("the correlated permission reply did not refuse the request")
	}
}

func (f acpFixture) replyFrame(t *testing.T, id string) acpFixtureWireFrame {
	t.Helper()
	var response acpFixtureWireFrame
	if !guardFixtureWait(f.ctx, func() bool {
		for _, frame := range f.wire.frames(t) {
			if string(frame.ID) == id && frame.Method == "" {
				response = frame
				return true
			}
		}
		return false
	}) {
		t.Fatal("the scripted request received no correlated response")
	}
	return response
}

type acpFixtureWire struct {
	io.WriteCloser
	mu   sync.Mutex
	data bytes.Buffer
}

type acpFixtureWireFrame struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func watchACPWire(p *guardProcess) *acpFixtureWire {
	w := &acpFixtureWire{WriteCloser: p.Input}
	p.Input = w
	return w
}

func (w *acpFixtureWire) Write(p []byte) (int, error) {
	w.mu.Lock()
	_, _ = w.data.Write(p)
	w.mu.Unlock()
	return w.WriteCloser.Write(p)
}

func (w *acpFixtureWire) frames(t *testing.T) []acpFixtureWireFrame {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	data := w.data.Bytes()
	var frames []acpFixtureWireFrame
	for {
		line, rest, ok := bytes.Cut(data, []byte{'\n'})
		if !ok {
			return frames
		}
		var frame acpFixtureWireFrame
		if json.Unmarshal(line, &frame) != nil || frame.Version != "2.0" {
			t.Fatal("the runner wrote an invalid protocol frame")
		}
		frames = append(frames, frame)
		data = rest
	}
}

func (w *acpFixtureWire) requireNoGoal(t *testing.T) {
	t.Helper()
	for _, frame := range w.frames(t) {
		if frame.Method == "session/prompt" {
			t.Error("the runner attempted to write a goal")
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	data := w.data.Bytes()
	if len(data) > 0 && data[len(data)-1] != '\n' {
		t.Error("the runner left a partial frame on a refused or description-only session")
	}
}

func requireACPMethods(t *testing.T, wire *acpFixtureWire, want ...string) {
	t.Helper()
	var methods []string
	for _, frame := range wire.frames(t) {
		if frame.Method != "" {
			methods = append(methods, frame.Method)
		}
	}
	if !reflect.DeepEqual(methods, want) {
		t.Fatal("the scripted session received unexpected methods or ordering")
	}
}

func requireACPNoSelection(t *testing.T, wire *acpFixtureWire, id string) {
	t.Helper()
	for _, frame := range wire.frames(t) {
		var params struct {
			ConfigID string `json:"configId"`
		}
		if frame.Method == "session/set_config_option" &&
			json.Unmarshal(frame.Params, &params) == nil && params.ConfigID == id {
			t.Error("the runner sent a configuration value absent from the live options")
		}
	}
}

func requireACPHandshake(t *testing.T, wire *acpFixtureWire, dir string) {
	t.Helper()
	frames := wire.frames(t)
	if len(frames) < 2 || frames[0].Method != "initialize" || frames[1].Method != "session/new" {
		t.Fatal("the runner did not initialize before opening the session")
	}
	var init struct {
		Version      int `json:"protocolVersion"`
		Capabilities struct {
			FS       map[string]bool `json:"fs"`
			Terminal bool            `json:"terminal"`
			Meta     struct {
				JetBrains struct {
					Air struct {
						Version      int      `json:"version"`
						Capabilities []string `json:"capabilities"`
					} `json:"air"`
				} `json:"jetbrains"`
			} `json:"_meta"`
		} `json:"clientCapabilities"`
	}
	if json.Unmarshal(frames[0].Params, &init) != nil || init.Version != 1 ||
		init.Capabilities.Meta.JetBrains.Air.Version != 1 ||
		!reflect.DeepEqual(init.Capabilities.Meta.JetBrains.Air.Capabilities, []string{"sessionFailure"}) ||
		init.Capabilities.Terminal || init.Capabilities.FS["readTextFile"] || init.Capabilities.FS["writeTextFile"] {
		t.Error("the runner did not declare the implemented protocol version and capabilities")
	}
	var request struct {
		Directory string            `json:"cwd"`
		Servers   []json.RawMessage `json:"mcpServers"`
	}
	if json.Unmarshal(frames[1].Params, &request) != nil || request.Servers == nil || len(request.Servers) != 0 {
		t.Error("the session did not open with an explicit empty external tool server list")
	}
	if !filepath.IsAbs(request.Directory) {
		t.Error("the session did not request an absolute working directory")
	}
	if dir != "" {
		opened, err := os.Stat(dir)
		requested, requestErr := os.Stat(request.Directory)
		if err != nil || requestErr != nil || !os.SameFile(opened, requested) {
			t.Error("the session did not request the exact held directory")
		}
	}
}

func requireACPSession(t *testing.T, session *acpSession, err error) {
	t.Helper()
	if err != nil || session == nil {
		t.Fatal("the live session did not open")
	}
}

func requireACPChoices(t *testing.T, got sessionChoices, err error, mode, model, effort string) {
	t.Helper()
	if err != nil || got.ModeID != mode || got.ModelID != model || got.EffortID != effort {
		t.Fatal("the session did not report the confirmed mode, model and effort")
	}
}

func requireACPReason(t *testing.T, err error, want linkv1.AgentReportReason) {
	t.Helper()
	var failure interface {
		Reason() linkv1.AgentReportReason
	}
	if !errors.As(err, &failure) || failure.Reason() != want {
		t.Fatalf("the session did not return the fixed start reason %s", want)
	}
	if strings.Contains(err.Error(), acpFixturePrivate) {
		t.Error("the fixed start error included unscreened adapter data")
	}
}

func requireACPPrompt(t *testing.T, f acpFixture, session *acpSession, text string, output OutputOptions) <-chan linkv1.TurnOutcome {
	t.Helper()
	if output.TryEmit == nil {
		output = acpPermissionOutput(new(outputEventRecorder))
	}
	terminal, err := session.prompt(f.ctx, text, output)
	if err != nil || terminal == nil {
		t.Fatal("the session did not confirm a complete prompt write")
	}
	return terminal
}

func requireACPOutcome(t *testing.T, ctx context.Context, terminal <-chan linkv1.TurnOutcome, want linkv1.TurnOutcome) {
	t.Helper()
	select {
	case got, ok := <-terminal:
		if !ok || got != want {
			t.Fatalf("the matched terminal outcome was %s, want %s", got, want)
		}
	case <-ctx.Done():
		t.Fatalf("the session did not report the matched terminal outcome %s", want)
	}
}

func acpPermissionOutput(recorded *outputEventRecorder) OutputOptions {
	return OutputOptions{
		AgentID: "fixture-agent", StartID: "fixture-start", RunID: "fixture-run", Turn: 1,
		Filter: OutputFilter{Display: func(text string, _ int) string {
			if text == acpFixturePrivate {
				return "Screened tool subject"
			}
			return text
		}},
		TryEmit: func(_ context.Context, event *linkv1.Event) (bool, error) {
			recorded.add(proto.CloneOf(event))
			return true, nil
		},
	}
}

func requireACPPermissionNote(t *testing.T, recorded *outputEventRecorder, withTitle bool) {
	t.Helper()
	events := recorded.snapshot()
	if len(events) != 1 {
		t.Fatalf("the permission request produced %d events, want one refusal note", len(events))
	}
	row := events[0].GetThreadOutput()
	note := row.GetNote()
	if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE ||
		note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED ||
		row.GetAgentId() != "fixture-agent" ||
		row.GetStartId() != "fixture-start" || row.GetRunId() != "fixture-run" || row.GetTurn() != 1 || row.GetItemId() == "" {
		t.Fatal("the permission note did not carry its fixed kind and exact turn identity")
	}
	if (withTitle && note.GetSubject() != "Screened tool subject") || (!withTitle && note.Subject != nil) {
		t.Error("the permission note did not carry the expected optional screened subject")
	}
}

// The tests below cover the second half of item 3: the clean session of issue
// 1723 and the folder proof of issue 1777, decisions 36 to 38 of the plan.
// The scripted agent stands in for the adapter. Its start report is a
// notification with the method _claude/sdkMessage. The position of the
// message inside the parameters is an assumption the orchestrator confirms.

const (
	acpHeldPlaceholder  = "@held-checkout@"
	acpAliasPlaceholder = "@held-alias@"
	acpOtherPlaceholder = "@other-folder@"
	acpReportMethod     = "_claude/sdkMessage"
	acpCleanText        = "Held folder text."
	acpLaterPrompt      = "A later prompt in the same session."
)

// acpFixtureBuiltins stands in for the pinned built-in set of the adapter
// version. The real names come from the orchestrator, not from this test.
var acpFixtureBuiltins = acpBuiltins{
	Plugins: []string{"fixture-builtin-plugin", "fixture-second-plugin"},
	Skills:  []string{"fixture-builtin-skill", "fixture-second-skill"},
}

func TestSprint5CleanSession(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	t.Run("session_new_recipe", func(t *testing.T) {
		t.Parallel()
		f := build.startReported(t, acpAutoScript())
		f.autoSession(t)
		frames := f.wire.frames(t)
		if len(frames) < 2 || frames[1].Method != "session/new" {
			t.Fatal("the runner did not open the session after initialization")
		}
		if !acpSameParams(frames[1].Params, acpCleanSessionParams(f.dir.Name())) {
			t.Error("session/new did not carry exactly the recorded clean session recipe")
		}
	})

	t.Run("adapter_environment", func(t *testing.T) {
		t.Parallel()
		root := claimTestRoot(t)
		program, digest := acpEnvironmentProgram(t, root)
		dir := newClaimTestDirectory(t, filepath.Join(root, "checkout"))
		allowed := []string{
			"PATH=/usr/bin:/bin", "HOME=" + root, "USER=fixture", "LOGNAME=fixture", "SHELL=/bin/sh",
			"LANG=C", "LC_ALL=C", "TERM=dumb", "TMPDIR=" + root, "TZ=UTC",
		}
		source := append(slices.Clone(allowed),
			"CLAUDE_CONFIG_DIR="+filepath.Join(root, "claude-config"),
			"CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=0",
			"CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR=0", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=0", "ENABLE_CLAUDEAI_MCP_SERVERS=true", "DISABLE_AUTOUPDATER=0",
			"FIXTURE_UNRELATED=present",
		)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		p, err := startGuard(ctx, guardSpec{
			Helper: build.helper, Directory: dir, Env: source,
			JournalPath: filepath.Join(root, "runner", "start.json"),
			Launch:      adapterLaunch{Program: program, Version: "fixture", Members: map[string][32]byte{program: digest}},
		})
		if err != nil || p == nil {
			t.Fatal("the private guard did not launch the environment probe")
		}
		t.Cleanup(func() { stopACPFixture(t, p) })
		_ = p.Input.Close()
		printed := make(chan []byte, 1)
		go func() {
			data, _ := io.ReadAll(io.LimitReader(p.Output, 1<<16))
			printed <- data
		}()
		var data []byte
		select {
		case data = <-printed:
		case <-ctx.Done():
			t.Fatal("the environment probe did not finish")
		}
		got := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
		want := append(slices.Clone(allowed),
			"CLAUDE_BASH_MAINTAIN_PROJECT_WORKING_DIR=1", "CLAUDE_CODE_DISABLE_BACKGROUND_TASKS=1",
			"CLAUDE_CODE_DISABLE_WORKFLOWS=1", "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=0",
			"CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", "ENABLE_CLAUDEAI_MCP_SERVERS=false", "DISABLE_AUTOUPDATER=1")
		slices.Sort(got)
		slices.Sort(want)
		for _, entry := range got {
			if strings.HasPrefix(entry, "CLAUDE_CONFIG_DIR=") {
				t.Error("the adapter received a configuration folder, which would lose the sign-in")
			}
		}
		if !slices.Equal(got, want) {
			t.Error("the adapter environment was not exactly the allowed keys and the clean session variables")
		}
	})

	t.Run("start_report", func(t *testing.T) {
		t.Parallel()
		const refused = linkv1.AgentReportReason_AGENT_REPORT_REASON_START_REPORT_REFUSED
		for _, tc := range []struct {
			name     string
			report   func(acpStartReport) acpStartReport
			builtins *acpBuiltins
			refused  bool
		}{
			{name: "pinned_builtins", report: func(r acpStartReport) acpStartReport { return r }},
			{name: "subset_of_builtins", report: func(r acpStartReport) acpStartReport {
				r.Plugins, r.Skills = acpPlugins("fixture-second-plugin"), []string{}
				return r
			}},
			{name: "tool_server_listed", refused: true, report: func(r acpStartReport) acpStartReport {
				r.Servers = []acpFields{{"name": "user-tools", "status": "connected"}}
				return r
			}},
			{name: "plugin_outside_builtins", refused: true, report: func(r acpStartReport) acpStartReport {
				r.Plugins = append(r.Plugins, acpPlugins("user-plugin")...)
				return r
			}},
			{name: "skill_of_an_account_switch", report: func(r acpStartReport) acpStartReport {
				r.Skills = append(r.Skills, "new-skill")
				return r
			}},
			{name: "skill_of_another_plugin", refused: true, report: func(r acpStartReport) acpStartReport {
				r.Skills = append(r.Skills, "user-plugin:user-skill")
				return r
			}},
			{name: "no_builtin_set_supplied", refused: true, builtins: &acpBuiltins{},
				report: func(r acpStartReport) acpStartReport { return r }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				script := acpAutoScript().turn(acpFixtureGoal).
					startReport(acpFixtureSession, tc.report(acpCleanReport(acpHeldPlaceholder))).
					text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
				f := build.startReported(t, script)
				session := f.cleanSession(t)
				if tc.builtins != nil {
					session.builtins = *tc.builtins
				}
				recorded := new(outputEventRecorder)
				terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
				if !tc.refused {
					requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
					requireACPCleanText(t, recorded)
					return
				}
				requireACPTurnRefused(t, f.ctx, session, terminal, recorded, refused)
			})
		}

		t.Run("tool_server_on_a_later_turn", func(t *testing.T) {
			t.Parallel()
			report := acpCleanReport(acpHeldPlaceholder)
			report.Servers = []acpFields{{"name": "user-tools", "status": "connected"}}
			script := acpFirstCleanTurn().turn(acpLaterPrompt).startReport(acpFixtureSession, report).
				text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
			f := build.startReported(t, script)
			session := f.cleanSession(t)
			f.requireFirstCleanTurn(t, session)
			recorded := new(outputEventRecorder)
			terminal := requireACPPrompt(t, f, session, acpLaterPrompt, acpCleanOutput(recorded, 2))
			requireACPTurnRefused(t, f.ctx, session, terminal, recorded, refused)
		})
	})
}

func TestSprint5FolderProof(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	const changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
	held := func(cwd string) acpStartReport { return acpCleanReport(cwd) }
	cases := []struct {
		name       string
		frames     func(acpScript) acpScript
		proved     bool
		cancel     bool
		replace    bool
		permission bool
	}{
		{name: "report_names_the_held_folder", proved: true, permission: true, frames: func(s acpScript) acpScript {
			return s.startReport(acpFixtureSession, held(acpHeldPlaceholder)).toolCall().text(acpCleanText).
				permission(73, "Read the held file", []acpFields{acpPermissionOption("deny", "reject_once")}).
				permissionReply("deny")
		}},
		{name: "report_names_the_held_folder_through_an_alias", proved: true, frames: func(s acpScript) acpScript {
			return s.startReport(acpFixtureSession, held(acpAliasPlaceholder)).text(acpCleanText)
		}},
		{name: "absent_report", frames: func(s acpScript) acpScript { return s }},
		{name: "text_before_report", cancel: true, frames: func(s acpScript) acpScript {
			return s.text(acpCleanText).startReport(acpFixtureSession, held(acpHeldPlaceholder)).text(acpCleanText)
		}},
		{name: "tool_call_before_report", cancel: true, frames: func(s acpScript) acpScript {
			return s.toolCall().startReport(acpFixtureSession, held(acpHeldPlaceholder)).text(acpCleanText)
		}},
		{name: "permission_request_before_report", cancel: true, permission: true, frames: func(s acpScript) acpScript {
			return s.permission(73, "Read the held file", []acpFields{acpPermissionOption("deny", "reject_once")}).
				startReport(acpFixtureSession, held(acpHeldPlaceholder)).text(acpCleanText)
		}},
		{name: "report_of_another_session", cancel: true, frames: func(s acpScript) acpScript {
			return s.startReport("a-different-session", held(acpHeldPlaceholder)).text(acpCleanText)
		}},
		{name: "report_names_another_folder", cancel: true, frames: func(s acpScript) acpScript {
			return s.startReport(acpFixtureSession, held(acpOtherPlaceholder)).text(acpCleanText)
		}},
		{name: "checkout_replaced_after_the_last_comparison", cancel: true, replace: true, frames: func(s acpScript) acpScript {
			return s.mark("../prompt-read").wait("../replace-release").
				startReport(acpFixtureSession, held(acpHeldPlaceholder)).text(acpCleanText)
		}},
	}

	for _, later := range []bool{false, true} {
		name, prompt, turn := "first_turn", acpFixtureGoal, uint64(1)
		if later {
			name, prompt, turn = "later_turn", acpLaterPrompt, 2
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					script := acpAutoScript()
					if later {
						script = acpFirstCleanTurn()
					}
					script = tc.frames(script.turn(prompt))
					switch {
					case tc.proved || !tc.cancel:
						script = script.reply(acpFields{"stopReason": "end_turn"})
					default:
						script = script.wait("../end-release").reply(acpFields{"stopReason": "cancelled"})
					}
					f := build.startReported(t, script)
					session := f.cleanSession(t)
					if later {
						f.requireFirstCleanTurn(t, session)
					}
					recorded := new(outputEventRecorder)
					terminal := requireACPPrompt(t, f, session, prompt, acpCleanOutput(recorded, turn))
					if tc.replace {
						f.requireRootMarker(t, "prompt-read")
						f.replaceCheckout(t)
						f.releaseRoot(t, "replace-release")
					}
					if tc.proved {
						requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
						requireACPCleanText(t, recorded)
						if tc.permission {
							f.requirePermissionReply(t, "73", "deny")
							requireACPCleanNoteAndTool(t, recorded)
						}
						return
					}
					if tc.cancel {
						f.requireTurnCancel(t)
						f.releaseRoot(t, "end-release")
					}
					requireACPTurnRefused(t, f.ctx, session, terminal, recorded, changed)
					if tc.permission {
						f.requireNoSelectedReply(t, "73")
						// Decision 42: the request before the proof is answered, and the answer is cancelled.
						f.requirePermissionReply(t, "73", "")
					}
				})
			}
		})
	}

	t.Run("report_limits", func(t *testing.T) {
		t.Parallel()
		t.Run("large_skipped_field", func(t *testing.T) {
			t.Parallel()
			report := held(acpHeldPlaceholder)
			report.Tools = make([]string, 0, 20000)
			for i := range 20000 {
				report.Tools = append(report.Tools, "FixtureTool"+strings.Repeat("x", 8)+string(rune('a'+i%26)))
			}
			script := acpAutoScript().turn(acpFixtureGoal).startReport(acpFixtureSession, report).
				text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
			f := build.startReported(t, script)
			session := f.cleanSession(t)
			recorded := new(outputEventRecorder)
			terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
			requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			requireACPCleanText(t, recorded)
		})

		t.Run("overlong_working_directory", func(t *testing.T) {
			t.Parallel()
			report := held("/" + strings.Repeat("x", 2*maxPendingOutput))
			script := acpAutoScript().turn(acpFixtureGoal).startReport(acpFixtureSession, report).
				text(acpCleanText).reply(acpFields{"stopReason": "end_turn"})
			f := build.startReported(t, script)
			session := f.cleanSession(t)
			recorded := new(outputEventRecorder)
			terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
			select {
			case got, ok := <-terminal:
				if ok {
					t.Errorf("an unbounded start report let the turn end with the outcome %s", got)
				}
			case <-f.ctx.Done():
				t.Fatal("the turn with an unbounded start report did not end")
			}
			if events := recorded.snapshot(); len(events) != 0 {
				t.Errorf("an unbounded start report let %d events of the turn through", len(events))
			}
			if err := session.turnFailure(); err != nil {
				var failure interface {
					Reason() linkv1.AgentReportReason
				}
				if !errors.As(err, &failure) || failure.Reason() != changed &&
					failure.Reason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER {
					t.Error("an unbounded start report ended the turn with an unexpected reason")
				}
			}
		})
	})

	// Decision 42: a turn that ends before its start report, for a cause other
	// than the folder, keeps its own cause. The case absent_report above still
	// covers a turn that ends normally with no report, which stays folder changed.
	t.Run("ending_before_report", func(t *testing.T) {
		t.Parallel()
		endings := []struct {
			name   string
			frames func(acpScript) acpScript
			// outcome is the turn outcome the ending has on a proved turn today.
			// Zero means that the turn channel closes without an outcome.
			outcome linkv1.TurnOutcome
			// reason is the only fixed reason that the session may name instead of none.
			reason linkv1.AgentReportReason
		}{
			// The built code maps the error code -32000, Authentication required, to signed out.
			{"signed_out_reply", func(s acpScript) acpScript { return s.failure(-32000) },
				linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT, linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT},
			// The built code maps every other error code to failed.
			{"error_reply", func(s acpScript) acpScript { return s.failure(-32603) },
				linkv1.TurnOutcome_TURN_OUTCOME_FAILED, linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER},
			// The scenario ends after the prompt is read, so the scripted agent exits.
			{"adapter_exit", func(s acpScript) acpScript { return s },
				0, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED},
			{"output_closed", func(s acpScript) acpScript { return s.closeOutput().wait("../stay") },
				0, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED},
		}
		for _, later := range []bool{false, true} {
			name, prompt, turn := "first_turn", acpFixtureGoal, uint64(1)
			if later {
				name, prompt, turn = "later_turn", acpLaterPrompt, 2
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				for _, tc := range endings {
					t.Run(tc.name, func(t *testing.T) {
						t.Parallel()
						script := acpAutoScript()
						if later {
							script = acpFirstCleanTurn()
						}
						f := build.startReported(t, tc.frames(script.turn(prompt)))
						session := f.cleanSession(t)
						if later {
							f.requireFirstCleanTurn(t, session)
						}
						recorded := new(outputEventRecorder)
						terminal := requireACPPrompt(t, f, session, prompt, acpCleanOutput(recorded, turn))
						requireACPOwnEnding(t, f.ctx, session, terminal, recorded, tc.outcome, tc.reason)
					})
				}
			})
		}
	})
}

// requireACPOwnEnding requires that a turn which ended before its start report
// for a cause other than the folder keeps that cause (decision 42). An error
// reply keeps its turn outcome, an exit or an end of output closes the turn
// without an outcome, and the session never names folder changed.
func requireACPOwnEnding(t *testing.T, ctx context.Context, session *acpSession, terminal <-chan linkv1.TurnOutcome,
	recorded *outputEventRecorder, want linkv1.TurnOutcome, reason linkv1.AgentReportReason) {
	t.Helper()
	select {
	case got, ok := <-terminal:
		switch {
		case want != 0 && !ok:
			t.Errorf("the turn closed without an outcome, want the outcome %s that its reply has without a start report", want)
		case want != 0 && got != want:
			t.Errorf("the turn ended with the outcome %s, want %s", got, want)
		case want == 0 && ok:
			t.Errorf("the turn ended with the outcome %s, want an end without an outcome", got)
		}
	case <-ctx.Done():
		t.Fatal("the turn that ended before its start report did not end")
	}
	if events := recorded.snapshot(); len(events) != 0 {
		t.Errorf("the turn passed on %d events without a start report", len(events))
	}
	err := session.turnFailure()
	if err == nil {
		return
	}
	var failure interface {
		Reason() linkv1.AgentReportReason
	}
	switch {
	case !errors.As(err, &failure):
		t.Error("the session named no fixed reason for the turn that ended before its start report")
	case failure.Reason() == linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED:
		t.Errorf("the session named %s for a turn that ended for its own cause before its start report, want none or %s",
			failure.Reason(), reason)
	case failure.Reason() != reason:
		t.Errorf("the session named %s for the turn that ended before its start report, want none or %s", failure.Reason(), reason)
	}
	if strings.Contains(err.Error(), acpFixturePrivate) {
		t.Error("the reason of the ended turn included unscreened adapter data")
	}
}

// acpStartReport writes the members of the adapter's start report in a fixed
// order. The tools come before the working directory, so a large tool list
// must be skipped before the directory can be read.
type acpStartReport struct {
	Type      string      `json:"type"`
	Subtype   string      `json:"subtype"`
	Tools     []string    `json:"tools"`
	CWD       string      `json:"cwd"`
	SessionID string      `json:"session_id"`
	Servers   []acpFields `json:"mcp_servers"`
	Model     string      `json:"model"`
	Mode      string      `json:"permissionMode"`
	Skills    []string    `json:"skills"`
	Plugins   []acpFields `json:"plugins"`
}

func acpCleanReport(cwd string) acpStartReport {
	return acpStartReport{
		Type: "system", Subtype: "init", Tools: []string{"Read", "Edit"}, CWD: cwd,
		SessionID: "fixture-adapter-session", Servers: []acpFields{}, Model: "local", Mode: "auto",
		Skills: slices.Clone(acpFixtureBuiltins.Skills), Plugins: acpPlugins(acpFixtureBuiltins.Plugins...),
	}
}

func acpPlugins(names ...string) []acpFields {
	plugins := make([]acpFields, 0, len(names))
	for _, name := range names {
		plugins = append(plugins, acpFields{"name": name})
	}
	return plugins
}

func (s acpScript) startReport(session string, report acpStartReport) acpScript {
	return s.frame(acpFields{"method": acpReportMethod, "params": struct {
		SessionID string         `json:"sessionId"`
		Message   acpStartReport `json:"message"`
	}{session, report}})
}

func (s acpScript) text(text string) acpScript {
	return s.frame(runnerText(text))
}

func (s acpScript) toolCall() acpScript {
	return s.frame(acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession +
		`","update":{"sessionUpdate":"tool_call","toolCallId":"fixture-held-tool","title":"Read the held file","status":"pending"}}`)})
}

// acpFirstCleanTurn is a first turn that proves the held folder.
func acpFirstCleanTurn() acpScript {
	return acpAutoScript().turn(acpFixtureGoal).
		startReport(acpFixtureSession, acpCleanReport(acpHeldPlaceholder)).
		text("First turn text.").reply(acpFields{"stopReason": "end_turn"})
}

func (f acpFixture) requireFirstCleanTurn(t *testing.T, session *acpSession) {
	t.Helper()
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpCleanOutput(recorded, 1))
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if acpJoinedText(recorded) != "First turn text." {
		t.Fatal("the first turn that proved the held folder did not pass its text on")
	}
}

func acpCleanSessionParams(dir string) json.RawMessage {
	data, err := json.Marshal(acpFields{
		"cwd": dir, "mcpServers": []any{},
		"_meta": acpFields{"claudeCode": acpFields{
			"options": acpFields{
				"settingSources": []any{}, "strictMcpConfig": true,
				"disallowedTools": []string{"Agent", "Task", "Workflow", "TeamCreate", "SendMessage"},
				"settings": acpFields{
					"disableRemoteControl": true, "remoteControlAtStartup": false,
					"disableClaudeAiConnectors": true, "autoMemoryEnabled": false,
					"syncClaudeAiSkills": false, "syncClaudeAiPlugins": false,
				},
			},
			"emitRawSDKMessages": []acpFields{{"type": "system", "subtype": "init"}, {"type": "system", "subtype": "task_started"}},
		}},
	})
	if err != nil {
		panic(err)
	}
	return data
}

func acpSameParams(got, want json.RawMessage) bool {
	var left, right any
	return json.Unmarshal(got, &left) == nil && json.Unmarshal(want, &right) == nil && reflect.DeepEqual(left, right)
}

// acpEnvironmentProgram copies the system env program so that the guard can
// pin it as an owner-controlled adapter that prints its own environment. On
// macOS it returns the system program itself.
func acpEnvironmentProgram(t *testing.T, root string) (string, [32]byte) {
	t.Helper()
	found, err := exec.LookPath("env")
	if err != nil {
		t.Fatal("could not find the env program for the environment probe")
	}
	resolved, err := filepath.EvalSymlinks(found)
	if err != nil {
		t.Fatal("could not resolve the env program for the environment probe")
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		t.Fatal("could not read the env program for the environment probe")
	}
	if runtime.GOOS == "darwin" {
		// macOS kills a copy of a system program at its first instruction, so
		// the probe runs the program in place. The guard accepts it there,
		// because it is owned by root and not writable by anyone else.
		return resolved, sha256.Sum256(data)
	}
	if err := os.Mkdir(filepath.Join(root, "bin"), 0o700); err != nil {
		t.Fatal("could not make the folder of the environment probe")
	}
	program := filepath.Join(root, "bin", "env")
	if err := os.WriteFile(program, data, 0o500); err != nil {
		t.Fatal("could not write the environment probe")
	}
	return program, sha256.Sum256(data)
}

// startReported starts the scripted agent like start, and replaces the folder
// placeholders of the scenario with the held checkout, a symbolic link to it
// and another existing folder.
func (b acpFixtureBuild) startReported(t *testing.T, script acpScript) acpFixture {
	t.Helper()
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	dir := newClaimTestDirectory(t, filepath.Join(root, "checkout"))
	other, alias := filepath.Join(root, "other"), filepath.Join(root, "alias")
	if os.Mkdir(other, 0o700) != nil || os.Symlink(dir.Name(), alias) != nil {
		t.Fatal("could not prepare the folders of the start report")
	}
	// The scenario writes its own start reports, so the scripted agent sends none of its own.
	data, err := json.Marshal(struct {
		Manual bool      `json:"manual_start_reports"`
		Steps  acpScript `json:"steps"`
	}{true, script})
	if err != nil {
		t.Fatal("could not prepare the offline protocol scenario")
	}
	for placeholder, path := range map[string]string{
		acpHeldPlaceholder: dir.Name(), acpAliasPlaceholder: alias, acpOtherPlaceholder: other,
	} {
		quoted, err := json.Marshal(path)
		if err != nil {
			t.Fatal("could not encode a folder of the start report")
		}
		data = bytes.ReplaceAll(data, []byte(placeholder), quoted[1:len(quoted)-1])
	}
	scenario := filepath.Join(root, "fixture-reported.json")
	if os.WriteFile(scenario, data, 0o600) != nil {
		t.Fatal("could not write the offline protocol scenario")
	}
	spec := guardSpec{Helper: b.helper, Directory: dir, Env: []string{"HOME=" + root},
		JournalPath: filepath.Join(root, "runner", "start.json"),
		Launch: adapterLaunch{
			Program: b.agent, Args: []string{scenario}, Version: "fixture", Members: map[string][32]byte{b.agent: b.digest},
		},
	}
	p, err := startGuard(ctx, spec)
	if err != nil || p == nil {
		t.Fatal("the private guard did not launch the scripted agent")
	}
	w := watchACPWire(p)
	t.Cleanup(func() { stopACPFixture(t, p) })
	return acpFixture{root: root, ctx: ctx, dir: dir, guard: p, wire: w}
}

func (f acpFixture) cleanSession(t *testing.T) *acpSession {
	t.Helper()
	session := f.autoSession(t)
	session.builtins = acpFixtureBuiltins
	return session
}

func acpCleanOutput(recorded *outputEventRecorder, turn uint64) OutputOptions {
	opts := acpPermissionOutput(recorded)
	opts.Turn = turn
	opts.Filter.NewText = func() TextStream { return &outputMaskStream{} }
	return opts
}

func acpJoinedText(recorded *outputEventRecorder) string {
	var joined strings.Builder
	for _, event := range recorded.snapshot() {
		if text := event.GetThreadOutput().GetText(); text != nil {
			joined.WriteString(text.GetText())
		}
	}
	return joined.String()
}

func requireACPCleanText(t *testing.T, recorded *outputEventRecorder) {
	t.Helper()
	if acpJoinedText(recorded) != acpCleanText {
		t.Error("a turn whose start report proved the held folder did not pass its text on")
	}
}

func requireACPCleanNoteAndTool(t *testing.T, recorded *outputEventRecorder) {
	t.Helper()
	notes, tools := 0, 0
	for _, event := range recorded.snapshot() {
		row := event.GetThreadOutput()
		if row.GetNote().GetKind() == linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED {
			notes++
		}
		if row.GetTool() != nil {
			tools++
		}
	}
	if notes != 1 || tools == 0 {
		t.Error("a turn whose start report proved the held folder did not pass on its tool and its refusal note")
	}
}

// requireACPTurnRefused requires that the turn ended without a turn outcome,
// that the session names the fixed reason, and that nothing of the turn passed.
func requireACPTurnRefused(t *testing.T, ctx context.Context, session *acpSession, terminal <-chan linkv1.TurnOutcome,
	recorded *outputEventRecorder, want linkv1.AgentReportReason) {
	t.Helper()
	select {
	case got, ok := <-terminal:
		if ok {
			t.Errorf("the turn ended with the outcome %s, want the fixed reason %s", got, want)
		}
	case <-ctx.Done():
		t.Fatalf("the turn did not end with the fixed reason %s", want)
	}
	if events := recorded.snapshot(); len(events) != 0 {
		t.Errorf("the turn passed on %d events without a start report that proves a clean session in the held folder", len(events))
	}
	// This check does not stop the test, so the caller's checks of the wire still run.
	err := session.turnFailure()
	var failure interface {
		Reason() linkv1.AgentReportReason
	}
	if !errors.As(err, &failure) || failure.Reason() != want {
		t.Errorf("the session did not name the fixed reason %s for the ended turn", want)
	} else if strings.Contains(err.Error(), acpFixturePrivate) {
		t.Error("the fixed reason of the ended turn included unscreened adapter data")
	}
}

func (f acpFixture) requireTurnCancel(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(f.ctx, 5*time.Second)
	defer cancel()
	if !guardFixtureWait(ctx, func() bool {
		for _, frame := range f.wire.frames(t) {
			var params struct {
				SessionID string `json:"sessionId"`
			}
			if frame.Method == "session/cancel" && json.Unmarshal(frame.Params, &params) == nil &&
				params.SessionID == acpFixtureSession {
				return true
			}
		}
		return false
	}) {
		t.Error("the runner did not cancel a turn whose start report did not prove the held folder")
	}
}

func (f acpFixture) requireNoSelectedReply(t *testing.T, id string) {
	t.Helper()
	for _, frame := range f.wire.frames(t) {
		if string(frame.ID) != id || frame.Method != "" {
			continue
		}
		var result struct {
			Outcome struct {
				Kind string `json:"outcome"`
			} `json:"outcome"`
		}
		if frame.Error != nil || json.Unmarshal(frame.Result, &result) != nil || result.Outcome.Kind != "cancelled" {
			t.Error("the runner answered a permission request before a start report proved the held folder")
		}
	}
}

func (f acpFixture) requireRootMarker(t *testing.T, name string) {
	t.Helper()
	path := filepath.Join(f.root, name)
	if !guardFixtureWait(f.ctx, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}) {
		t.Fatal("the scripted agent did not reach its expected step")
	}
}

func (f acpFixture) releaseRoot(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
}

// replaceCheckout moves the held checkout aside and puts a new folder at its
// saved name, after the last comparison of item 5 before the prompt.
func (f acpFixture) replaceCheckout(t *testing.T) {
	t.Helper()
	if err := os.Rename(f.dir.Name(), filepath.Join(f.root, "held")); err != nil {
		t.Fatal("could not move the held checkout")
	}
	if err := os.Mkdir(f.dir.Name(), 0o700); err != nil {
		t.Fatal("could not make the substitute checkout")
	}
}
