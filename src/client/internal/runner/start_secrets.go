package runner

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The secrets of a start's tool servers, stage 2, part 10, rules 15b to 15g. The owner keeps a
// secret in OpenBao, and a harness document names it by reference. The server composes the
// reference into the form that the harness reads from its own environment, and the client fetches
// the values of the current start with GetStartSecrets. It keeps them in memory and in the handoffs
// that pipes carry to a keeper and a guard, and the guard passes them in the harness's environment.
// No value is written into a file, a journal, a launch record or a log.

// startSecretPrefix starts the name of every variable that carries a start's secret. The owner's
// agent_environment refuses every name that starts with LGTM_ (config.RefusedAgentEnvironmentName).
const startSecretPrefix = "LGTM_SECRET_"

// Bounds of a start's secrets, from rule 15b and GetStartSecretsResponse.
const (
	maxStartSecrets     = 64
	maxSecretNameBytes  = 64
	maxSecretValueBytes = 4096
)

// startSecret is one variable of a start's secrets and its value.
type startSecret struct {
	Variable string
	Value    string
}

// secretReferenceForm returns the text that a pinned release reads as the value of a variable of its
// own environment, or "" for a harness without such a form (rule 15d). The fixture is
// TestSecretReferenceFormsOfThePinnedReleases: Claude Code 0.113.0 expands ${NAME} in the env and
// headers of a tool server. Codex 0.172.0 expands no reference inside a value. It forwards a named
// variable only through the keys env_vars, bearer_token_env_var and env_http_headers, so a document
// of Codex that names a secret is refused. Gemini and Cursor wait for part 7's preflight.
func secretReferenceForm(harness, variable string) string {
	switch harness {
	case "", claudeHarness:
		return "${" + variable + "}"
	}
	return ""
}

// validStartSecretVariable accepts LGTM_SECRET_ and a name of rule 15b: 1 to 64 bytes of capital
// letters, digits and underscores.
func validStartSecretVariable(variable string) bool {
	name, ok := strings.CutPrefix(variable, startSecretPrefix)
	if !ok || name == "" || len(name) > maxSecretNameBytes || !config.RefusedAgentEnvironmentName(variable) {
		return false
	}
	for i := range len(name) {
		if c := name[i]; !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// validStartSecrets checks the secrets of a launch: at most 64, each name once, and each value 1 to
// 4,096 bytes without a zero byte.
func validStartSecrets(secrets []startSecret) bool {
	if len(secrets) > maxStartSecrets {
		return false
	}
	seen := make(map[string]bool, len(secrets))
	for _, secret := range secrets {
		if !validStartSecretVariable(secret.Variable) || seen[secret.Variable] || secret.Value == "" ||
			len(secret.Value) > maxSecretValueBytes || strings.ContainsRune(secret.Value, 0) {
			return false
		}
		seen[secret.Variable] = true
	}
	return true
}

// filesNameSecrets reports whether a start's files name a secret, so that the start fetches its
// values. A start without a reference makes no call.
func filesNameSecrets(files []*linkv1.AgentFile) bool {
	for _, file := range files {
		if bytes.Contains(file.GetContent(), []byte(startSecretPrefix)) {
			return true
		}
	}
	return false
}

// fetchStartSecrets fetches the values of the current start's secrets under the rules of
// fetchInstructions, checks their bounds, and has the output filter learn every value before it
// returns them (rule 15f). Every failure is errInstructionsMissing.
func fetchStartSecrets(ctx context.Context, caller StartFiles, request *linkv1.StartAgent, startID string,
	gap func(attempt int) time.Duration,
) ([]startSecret, error) {
	if caller == nil {
		return nil, errInstructionsMissing
	}
	if gap == nil {
		gap = instructionsGap
	}
	call := &linkv1.GetStartSecretsRequest{AgentId: request.GetAgentId(), StartId: startID}
	reply, err := retryStartCall(ctx, gap, func() (*linkv1.GetStartSecretsResponse, error) {
		return caller.GetStartSecrets(ctx, call)
	})
	if err != nil {
		return nil, err
	}
	secrets := make([]startSecret, 0, len(reply.GetSecrets()))
	values := make([]string, 0, len(reply.GetSecrets()))
	for _, secret := range reply.GetSecrets() {
		secrets = append(secrets, startSecret{Variable: secret.GetVariable(), Value: secret.GetValue()})
		values = append(values, secret.GetValue())
	}
	if !validStartSecrets(secrets) {
		return nil, errInstructionsMissing
	}
	caller.MaskStartSecrets(values...)
	return secrets, nil
}

// startSecretEnvironment returns the entries of the harness's environment that carry a start's
// secrets. The guard adds them after it chose the service's names, so no name of the service's
// environment replaces one.
func startSecretEnvironment(signIn *harnessSignIn) []string {
	if signIn == nil {
		return nil
	}
	env := make([]string, 0, len(signIn.Secrets))
	for _, secret := range signIn.Secrets {
		env = append(env, secret.Variable+"="+secret.Value)
	}
	return env
}
