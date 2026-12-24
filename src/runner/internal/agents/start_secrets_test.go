package agents

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
)

// Tests of the secrets of a start's tool servers (stage 2, part 10, rules 15b to 15g).

// TestStartSecretsReachOnlyTheHarnessEnvironment checks rule 15e: the guard passes a start's secrets
// from the runner's launch, never from the service's environment, and the owner's agent_environment
// refuses the names that they use.
func TestStartSecretsReachOnlyTheHarnessEnvironment(t *testing.T) {
	t.Parallel()
	if !config.RefusedAgentEnvironmentName("LGTM_SECRET_DOCS") {
		t.Error("agent_environment takes the name of a start's secret")
	}
	launch := adapterLaunch{Program: "/opt/adapter", Members: map[string][32]byte{"/opt/adapter": {}},
		SignIn: &harnessSignIn{Home: "/state/harness-homes/a", Secrets: []startSecret{{Variable: "LGTM_SECRET_DOCS", Value: "planted-docs-value"}}}}
	if !validGuardLaunch(launch) {
		t.Fatal("the guard refused a launch with a valid secret")
	}
	source := []string{"PATH=/usr/bin", "LGTM_SECRET_OTHER=from-the-service", AgentEnvironmentVariable + "=LGTM_SECRET_OTHER"}
	env, ok := guardEnvironment(source, launch)
	if !ok {
		t.Fatal("the guard refused the environment")
	}
	if !slices.Contains(env, "LGTM_SECRET_DOCS=planted-docs-value") {
		t.Errorf("the harness's environment lacks the start's secret: %v", env)
	}
	for _, entry := range env {
		if strings.HasPrefix(entry, "LGTM_SECRET_OTHER=") {
			t.Error("a secret name of the service's environment reached the harness")
		}
	}
	for name, secrets := range map[string][]startSecret{
		"a name without the prefix": {{Variable: "DOCS", Value: "x"}},
		"an empty value":            {{Variable: "LGTM_SECRET_DOCS", Value: ""}},
		"a value with a zero byte":  {{Variable: "LGTM_SECRET_DOCS", Value: "a\x00b"}},
		"a name twice":              {{Variable: "LGTM_SECRET_DOCS", Value: "a"}, {Variable: "LGTM_SECRET_DOCS", Value: "b"}},
	} {
		bad := launch
		bad.SignIn = &harnessSignIn{Secrets: secrets}
		if validGuardLaunch(bad) {
			t.Errorf("the guard took %s", name)
		}
	}
}

// TestStartSecretsAreFetchedWithinTheirBounds checks the bounds of GetStartSecretsResponse: at most
// 64 secrets, each a name of rule 15b with the prefix of the variables and a value of 1 to 4,096
// bytes.
func TestStartSecretsAreFetchedWithinTheirBounds(t *testing.T) {
	t.Parallel()
	request := signInStartRequest(claudeHarness, nil)
	ok := &startFilesDouble{secrets: []*linkv1.StartSecret{{Variable: "LGTM_SECRET_A", Value: "one"}, {Variable: "LGTM_SECRET_B_2", Value: "two"}}}
	secrets, err := fetchStartSecrets(t.Context(), ok, request, signInTestStart, noGap)
	if err != nil || len(secrets) != 2 || !slices.Equal(ok.masked, []string{"one", "two"}) {
		t.Fatalf("the fetch returned %v and masked %v (%v)", secrets, ok.masked, err)
	}
	many := make([]*linkv1.StartSecret, 65)
	for i := range many {
		many[i] = &linkv1.StartSecret{Variable: "LGTM_SECRET_" + strings.Repeat("A", i+1), Value: "v"}
	}
	for name, double := range map[string]*startFilesDouble{
		"65 secrets":         {secrets: many},
		"a lowercase name":   {secrets: []*linkv1.StartSecret{{Variable: "LGTM_SECRET_docs", Value: "v"}}},
		"a value too long":   {secrets: []*linkv1.StartSecret{{Variable: "LGTM_SECRET_A", Value: strings.Repeat("v", 4097)}}},
		"a final refusal":    {secretErr: connect.NewError(connect.CodePermissionDenied, errors.New("no"))},
		"a name of the host": {secrets: []*linkv1.StartSecret{{Variable: "HOME", Value: "/"}}},
	} {
		if _, err := fetchStartSecrets(t.Context(), double, request, signInTestStart, noGap); startupReason(err) != linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING {
			t.Errorf("%s ended with %v, want instructions missing", name, err)
		}
		if len(double.masked) != 0 {
			t.Errorf("%s was masked although the start refused it", name)
		}
	}
}

// TestSecretReferenceFormsOfThePinnedReleases records rule 15d's fixture: the form in which each
// pinned release reads a secret from its own environment.
//
//   - Claude Code 0.113.0 expands ${NAME} in the env and headers of a tool server from its own
//     environment. The companion's loader names "Missing environment variables" for a reference that
//     the environment lacks, and the server lgtm of every start with tools already uses this form.
//   - Codex 0.172.0 starts a tool server with an empty environment beside a short fixed list
//     (rmcp-runner/src/utils.rs, create_env_for_mcp_server) and does not expand a reference inside a
//     value. It forwards named variables only through the keys env_vars, bearer_token_env_var and
//     env_http_headers, which name a variable instead of holding a value. Codex therefore has no form
//     of a value, and a document that names a secret is refused for Codex.
func TestSecretReferenceFormsOfThePinnedReleases(t *testing.T) {
	t.Parallel()
	if got := secretReferenceForm(claudeHarness, "LGTM_SECRET_DOCS"); got != "${LGTM_SECRET_DOCS}" {
		t.Errorf("Claude Code's form is %q", got)
	}
	if got := secretReferenceForm(codexHarness, "LGTM_SECRET_DOCS"); got != "" {
		t.Errorf("Codex has the form %q, want none", got)
	}
	// The server lgtm of a start with tools reads its secret in the same form.
	params := (&acpSession{harness: claudeHarness, setup: acpSessionSetup{Harness: claudeHarness,
		Tools: &acpToolServer{Command: "/opt/lgtm"}}}).sessionParams("/work").(map[string]any)
	server := params["mcpServers"].([]any)[0].(map[string]any)
	if env := server["env"].([]map[string]string); env[0]["value"] != secretReferenceForm(claudeHarness, toolsTicketVariable) {
		t.Errorf("the server lgtm reads %q", env[0]["value"])
	}
}
