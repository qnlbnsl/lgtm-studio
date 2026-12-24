package agents

import (
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of the runner's part of sprint B of the design of 2026-12-02 about the rest of the website
// (s2-rest-B-C): the identity in an agent's environment, Claude Code's credit setting, the agent
// limit of the machine's standing, and GenerateText.

func TestGitIdentityInTheAgentsEnvironment(t *testing.T) {
	// Serial. This case changes the process environment.
	identity := &linkv1.GitIdentity{Name: "Maya Okafor", Email: "1+maya@users.noreply.github.com"}
	env := []string{"PATH=/usr/bin", "GIT_AUTHOR_NAME=Owner's own", "EDITOR=vi", AgentEnvironmentVariable + "=EDITOR GIT_AUTHOR_NAME"}
	got, ok := guardEnvironment(withGitIdentity(env, identity, ""), adapterLaunch{})
	if !ok {
		t.Fatal("the guard refused the environment")
	}
	for _, want := range []string{
		"GIT_AUTHOR_NAME=Maya Okafor", "GIT_AUTHOR_EMAIL=1+maya@users.noreply.github.com",
		"GIT_COMMITTER_NAME=Maya Okafor", "GIT_COMMITTER_EMAIL=1+maya@users.noreply.github.com", "EDITOR=vi",
	} {
		if !slices.Contains(got, want) {
			t.Errorf("the adapter's environment lacks %q: %q", want, got)
		}
	}
	if slices.Contains(got, "GIT_AUTHOR_NAME=Owner's own") {
		t.Error("the owner's own author stayed beside the account's")
	}
	if !slices.Equal(withGitIdentity(env, nil, ""), env) {
		t.Error("a start without an identity changed the environment")
	}

	// An agent supervisor without a chosen environment passes the runner's own, with the identity.
	t.Setenv("LGTM_TEST_IDENTITY_MARK", "kept")
	own, ok := guardEnvironment(withGitIdentity(nil, identity, ""), adapterLaunch{})
	if !ok || !slices.Contains(own, "GIT_COMMITTER_EMAIL=1+maya@users.noreply.github.com") ||
		!slices.Contains(own, "PATH="+os.Getenv("PATH")) {
		t.Fatalf("the runner's own environment did not carry the identity: %q", own)
	}
}

func TestClaudeCreditSettingInTheSession(t *testing.T) {
	t.Parallel()
	settingsOf := func(setup acpSessionSetup) map[string]any {
		t.Helper()
		data, err := json.Marshal((&acpSession{setup: setup}).sessionParams("/work"))
		if err != nil {
			t.Fatal(err)
		}
		var params struct {
			Meta struct {
				ClaudeCode struct {
					Options struct {
						Settings map[string]any `json:"settings"`
					} `json:"options"`
				} `json:"claudeCode"`
			} `json:"_meta"`
		}
		if err := json.Unmarshal(data, &params); err != nil {
			t.Fatal(err)
		}
		return params.Meta.ClaudeCode.Options.Settings
	}
	removed := settingsOf(acpSessionSetup{RemoveCredits: true})
	attribution, _ := removed["attribution"].(map[string]any)
	if len(attribution) != 2 || attribution["commit"] != "" || attribution["pr"] != "" {
		t.Fatalf("the session's attribution is %v, want empty texts for commits and pull requests", removed["attribution"])
	}
	if removed["disableRemoteControl"] != true || removed["autoMemoryEnabled"] != false {
		t.Fatalf("the credit setting lost the session's other settings: %v", removed)
	}
	if _, ok := settingsOf(acpSessionSetup{})["attribution"]; ok {
		t.Fatal("a start without removal turned the credits off")
	}
}

func TestAgentLimitOfTheStanding(t *testing.T) {
	t.Parallel()
	r := &Runner{opts: Options{Limit: 126}}
	one, zero, high := uint32(1), uint32(0), uint32(8193)
	expanded := uint32(8192)
	r.SetAgentLimit(&expanded)
	if r.startLimit() != 8192 {
		t.Fatalf("limit = %d after the owner raised it to 8192", r.startLimit())
	}
	r.SetAgentLimit(&one)
	if r.startLimit() != 1 {
		t.Fatalf("limit = %d after the owner set 1", r.startLimit())
	}
	for _, cleared := range []*uint32{nil, &zero, &high} {
		r.SetAgentLimit(&one)
		r.SetAgentLimit(cleared)
		if r.startLimit() != 126 {
			t.Fatalf("limit = %d after the owner's limit was cleared, want the machine's own", r.startLimit())
		}
	}
}

func generateScript(prompt, reply string) acpScript {
	config := func(mode string) []acpFields { return acpFixtureConfig(mode, "local", "medium") }
	report := acpStartReport{
		Type: "system", Subtype: "init", Tools: []string{"Read"}, CWD: acpHeldPlaceholder,
		SessionID: "fixture-adapter-session", Servers: []acpFields{}, Model: "local", Mode: "plan",
		Skills: []string{}, Plugins: []acpFields{},
	}
	return acpScript{}.open(config("default")).
		config("mode", "plan", config("plan")).
		config("model", "local", config("plan")).
		turn(prompt).startReport(acpFixtureSession, report).
		text(reply).reply(acpFields{"stopReason": "end_turn"})
}

func TestGenerateText(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	prompt := "Write a commit message.\n\ndiff --git a/x b/x"

	t.Run("the agent's text in plan mode", func(t *testing.T) {
		t.Parallel()
		f := build.describe(t, generateScript(prompt, "Add the parser"), descriptionFixtureFilter(), "fixture")
		text, err := f.describer.generate(f.ctx, &linkv1.GenerateText{Harness: "claude", ModelId: "local", Prompt: prompt})
		if err != nil || text != "Add the parser" {
			t.Fatalf("generate = %q, %v; want the agent's text", text, err)
		}
		if f.install {
			t.Error("a generation installed the adapter")
		}
		requireACPMethods(t, f.wire, "initialize", "session/new", "session/set_config_option", "session/set_config_option", "session/prompt")
	})

	t.Run("a model that the harness does not offer", func(t *testing.T) {
		t.Parallel()
		script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
			config("mode", "plan", acpFixtureConfig("plan", "local", "medium"))
		f := build.describe(t, script, descriptionFixtureFilter(), "fixture")
		_, err := f.describer.generate(f.ctx, &linkv1.GenerateText{Harness: "claude", ModelId: "absent", Prompt: prompt})
		if !errors.Is(err, acpChoiceRefused) {
			t.Fatalf("generate = %v, want the refusal of the model, which GenerateText reports as not available", err)
		}
	})

	t.Run("an invalid call", func(t *testing.T) {
		t.Parallel()
		r := &Runner{}
		_, refusal := r.GenerateText(t.Context(), &linkv1.GenerateText{Harness: "claude", ModelId: "local", Prompt: strings.Repeat("x", generatePromptLimit+1)})
		if refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER || refusal.GetDetail() != generateInvalid {
			t.Fatalf("refusal = %v", refusal)
		}
	})
}
