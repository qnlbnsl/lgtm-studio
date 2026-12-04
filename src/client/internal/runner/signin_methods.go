package runner

import (
	"encoding/json"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func (s *harnessSignIn) usesSharedMethod() bool {
	return s != nil && (s.APIKey != "" || len(s.CloudEnv) != 0)
}

// methodEnvironment adds credentials only after the owner's environment has been screened.
func methodEnvironment(launch adapterLaunch) ([]string, bool) {
	signIn := launch.SignIn
	if !signIn.usesSharedMethod() {
		return nil, signIn == nil || signIn.CloudFile == ""
	}
	if signIn.Home == "" || signIn.ClaudeToken != "" || signIn.CodexSession != "" {
		return nil, false
	}
	if len(signIn.CloudEnv) != 0 {
		return signIn.CloudEnv, signIn.APIKey == "" && (launch.Harness == "" || launch.Harness == claudeHarness || launch.Harness == antigravityHarness)
	}
	if !validClaudeToken(signIn.APIKey) || signIn.CloudFile != "" {
		return nil, false
	}
	switch launch.Harness {
	case "", claudeHarness:
		if native := launch.Native; native != nil && native.KeyVariable != "" {
			// A native program reads the key through apiKeyHelper (interactive.go).
			return []string{native.KeyVariable + "=" + signIn.APIKey}, true
		}
		return []string{"ANTHROPIC_API_KEY=" + signIn.APIKey}, true
	case codexHarness:
		// The pinned adapter reads the key from OPENAI_API_KEY and sends account/login/start
		// with type apiKey when its default authentication request selects api-key.
		return []string{"OPENAI_API_KEY=" + signIn.APIKey, `DEFAULT_AUTH_REQUEST={"methodId":"api-key"}`}, true
	case antigravityHarness:
		return []string{"GEMINI_API_KEY=" + signIn.APIKey}, true
	case cursorHarness:
		// The Cursor profile supplies the key and selects its in-memory credential store.
		return nil, true
	}
	return nil, false
}

const platformFileLimit = 32768

// Claude Code's documented authentication settings. The client owns the method selector and
// the credential path. Local credential profiles and gateway overrides are not shared secrets.
var cloudMethods = map[string]struct {
	selector string
	settings map[string]bool // True for settings that contain a credential.
	fileEnv  string
}{
	"bedrock": {"CLAUDE_CODE_USE_BEDROCK", map[string]bool{
		"AWS_REGION": false, "AWS_DEFAULT_REGION": false, "AWS_ACCESS_KEY_ID": true,
		"AWS_SECRET_ACCESS_KEY": true, "AWS_SESSION_TOKEN": true, "AWS_BEARER_TOKEN_BEDROCK": true,
	}, ""},
	"vertex": {"CLAUDE_CODE_USE_VERTEX", map[string]bool{
		"CLOUD_ML_REGION": false, "ANTHROPIC_VERTEX_PROJECT_ID": false,
	}, "GOOGLE_APPLICATION_CREDENTIALS"},
	"foundry": {"CLAUDE_CODE_USE_FOUNDRY", map[string]bool{
		"ANTHROPIC_FOUNDRY_RESOURCE": false, "ANTHROPIC_FOUNDRY_API_KEY": true,
		"ANTHROPIC_FOUNDRY_AUTH_TOKEN": true,
	}, ""},
}

func validPlatformMaterial(platform *linkv1.PlatformSecret) bool {
	method, ok := cloudMethods[platform.GetPlatform()]
	if !ok || len(platform.GetVariables()) > 16 || len(platform.GetCredentialsFile()) > platformFileLimit {
		return false
	}
	if platform.CredentialsFile != nil && (method.fileEnv == "" || len(platform.CredentialsFile) == 0) {
		return false
	}
	seen := make(map[string]bool, len(platform.GetVariables()))
	for _, variable := range platform.GetVariables() {
		name, value := variable.GetName(), variable.GetValue()
		if _, allowed := method.settings[name]; !allowed || seen[name] ||
			len(value) > 4096 || strings.ContainsRune(value, 0) {
			return false
		}
		seen[name] = true
	}
	return true
}

// PlatformSecrets validates a reply before the fetcher hands it to the runner and extracts the
// material that must be screened from outgoing text.
func PlatformSecrets(platform *linkv1.PlatformSecret) ([]string, bool) {
	if !validPlatformMaterial(platform) && !validAntigravityPlatform(platform) {
		return nil, false
	}
	method := cloudMethods[platform.GetPlatform()]
	var secrets []string
	for _, variable := range platform.GetVariables() {
		if method.settings[variable.GetName()] {
			secrets = append(secrets, variable.GetValue())
		}
	}
	if file := platform.GetCredentialsFile(); len(file) != 0 {
		var document map[string]json.RawMessage
		if json.Unmarshal(file, &document) != nil || document == nil {
			return nil, false
		}
		secrets = append(secrets, string(file))
		for _, name := range []string{"private_key", "client_secret", "refresh_token", "access_token"} {
			if raw, found := document[name]; found {
				var value string
				if json.Unmarshal(raw, &value) != nil {
					return nil, false
				}
				if value != "" {
					secrets = append(secrets, value, string(raw[1:len(raw)-1]))
					if name == "private_key" {
						for line := range strings.SplitSeq(value, "\n") {
							// A diagnostic can print a wrapped key body on separate lines.
							if len(line) >= 32 && !strings.HasPrefix(line, "-----") {
								secrets = append(secrets, strings.TrimSpace(line))
							}
						}
					}
				}
			}
		}
	}
	return secrets, true
}

func validAntigravityPlatform(platform *linkv1.PlatformSecret) bool {
	if platform.GetPlatform() != "vertex" || len(platform.GetCredentialsFile()) == 0 ||
		len(platform.GetCredentialsFile()) > platformFileLimit || len(platform.GetVariables()) != 2 {
		return false
	}
	have := map[string]bool{}
	for _, variable := range platform.GetVariables() {
		name, value := variable.GetName(), variable.GetValue()
		if name != "GOOGLE_CLOUD_PROJECT" && name != "GOOGLE_CLOUD_LOCATION" ||
			have[name] || value == "" || len(value) > 4096 || strings.ContainsRune(value, 0) {
			return false
		}
		have[name] = true
	}
	return true
}

func platformSignIn(state, id string, revision uint64, platform *linkv1.PlatformSecret) (*harnessSignIn, error) {
	return platformSignInForHarness(state, id, revision, platform, claudeHarness)
}

func platformSignInForHarness(state, id string, revision uint64, platform *linkv1.PlatformSecret, harness string) (*harnessSignIn, error) {
	valid := validPlatformMaterial(platform)
	if harness == antigravityHarness {
		valid = validAntigravityPlatform(platform)
	}
	if _, ok := PlatformSecrets(platform); !ok || !valid || revision == 0 {
		return nil, acpSignedOut
	}
	method := cloudMethods[platform.GetPlatform()]
	env := []string{method.selector + "=1"}
	if harness == antigravityHarness {
		env = []string{"AGY_ADC_AUTH=true"}
	}
	for _, variable := range platform.GetVariables() {
		env = append(env, variable.GetName()+"="+variable.GetValue())
	}
	path, err := cachePlatformCredentials(state, id, revision, platform.GetCredentialsFile())
	if err != nil {
		return nil, err
	}
	if path != "" {
		env = append(env, method.fileEnv+"="+path)
	}
	return &harnessSignIn{CloudEnv: env, CloudFile: path}, nil
}
