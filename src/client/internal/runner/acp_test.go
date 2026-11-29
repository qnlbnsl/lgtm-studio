package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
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
		// No link or outbox receives this description. The starts below represent
		// commands already admitted against the previous applied description.
		refusal := acpScript{}.initialize().expect("session/new", nil).failure(-32603)
		desc, err := build.describe(t, refusal, nil, "fixture").run()
		t.Run("description_not_applied", func(t *testing.T) {
			requireDescriptionFailure(t, desc, err, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER)
		})

		t.Run("choices_still_offered", func(t *testing.T) {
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
			script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
				config("mode", "auto", acpFixtureConfig("auto", "local", "medium"))
			f := build.start(t, script)
			start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
			start.ModelId = proto.String("withdrawn")
			session, err := openSession(f.ctx, f.guard, f.dir)
			requireACPSession(t, session, err)
			_, err = session.configure(f.ctx, start)
			requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
			f.requireNoGoal(t)
			requireACPNoSelection(t, f.wire, "model")
		})

		t.Run("effort_disappeared_on_model_switch", func(t *testing.T) {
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
			f.requireNoGoal(t)
			requireACPNoSelection(t, f.wire, "effort")
		})
	})

	t.Run("mismatched_reply_and_unapplied_mode", func(t *testing.T) {
		script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
			expect("session/set_config_option", acpSelection("mode", "auto")).
			frame(acpFields{"id": "unsolicited-config-id", "result": acpConfigResult(acpFixtureConfig("auto", "local", "medium"))}).
			reply(acpConfigResult(acpFixtureConfig("default", "local", "medium")))
		f := build.start(t, script)
		session, err := openSession(f.ctx, f.guard, f.dir)
		requireACPSession(t, session, err)
		_, err = session.configure(f.ctx, f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW))
		requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
		f.requireNoGoal(t)
	})

	t.Run("setup_sign_in_refusal", func(t *testing.T) {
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

	t.Run("cancelled_turn_retires_request_and_reuses_session", func(t *testing.T) {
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
		requireACPPermissionNote(t, recorded, true)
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

func buildACPFixture(t *testing.T) acpFixtureBuild {
	t.Helper()
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	build := acpFixtureBuild{helper: filepath.Join(root, "client-guard"), agent: filepath.Join(root, "scripted-agent")}
	for _, target := range []struct{ path, pkg string }{
		{build.agent, "../../clienttest/testdata/scripted-agent"},
		{build.helper, "../../cmd/lgtm-client"},
	} {
		cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", target.path, target.pkg)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off", "GOSUMDB=off")
		if err := cmd.Run(); err != nil {
			t.Fatal("could not build the offline scripted agent or the private guard role")
		}
		if err := os.Chmod(target.path, 0o500); err != nil {
			t.Fatal("could not make the fixture executable owner-controlled")
		}
	}
	data, err := os.ReadFile(build.agent)
	if err != nil {
		t.Fatal("could not verify the scripted agent executable")
	}
	build.digest = sha256.Sum256(data)
	return build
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
			t.Fatal("the client wrote an invalid protocol frame")
		}
		frames = append(frames, frame)
		data = rest
	}
}

func (w *acpFixtureWire) requireNoGoal(t *testing.T) {
	t.Helper()
	for _, frame := range w.frames(t) {
		if frame.Method == "session/prompt" {
			t.Error("the client attempted to write a goal")
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	data := w.data.Bytes()
	if len(data) > 0 && data[len(data)-1] != '\n' {
		t.Error("the client left a partial frame on a refused or description-only session")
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
			t.Error("the client sent a configuration value absent from the live options")
		}
	}
}

func requireACPHandshake(t *testing.T, wire *acpFixtureWire, dir string) {
	t.Helper()
	frames := wire.frames(t)
	if len(frames) < 2 || frames[0].Method != "initialize" || frames[1].Method != "session/new" {
		t.Fatal("the client did not initialize before opening the session")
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
		t.Error("the client did not declare the implemented protocol version and capabilities")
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
