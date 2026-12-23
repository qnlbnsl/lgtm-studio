package agents

import (
	"os"
	"os/exec"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

// Tests of the signing of an agent's commits with the machine's key, as the owner decided on
// 2026-12-07: the settings travel in the environment, after the owner's own, and reach the adapter
// through the guard.

func TestSignedIdentityInTheAgentsEnvironment(t *testing.T) {
	// Serial. This case changes the process environment.
	identity := &linkv1.GitIdentity{Name: "Maya Okafor", Email: "1+maya@users.noreply.github.com", Sign: true}
	// The owner's pairs already give Git one setting.
	env := []string{"PATH=/usr/bin", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.editor", "GIT_CONFIG_VALUE_0=vi",
		AgentEnvironmentVariable + "=GIT_CONFIG_COUNT GIT_CONFIG_KEY_0 GIT_CONFIG_VALUE_0"}
	got, ok := guardEnvironment(withGitIdentity(env, identity, "/state/signing/id_ed25519"), adapterLaunch{})
	if !ok {
		t.Fatal("the guard refused the environment")
	}
	want := []gitenv.Setting{{Key: "core.editor", Value: "vi"}}
	want = append(want, signing.KeySettings("/state/signing/id_ed25519")...)
	if settings := gitenv.Settings(got); !slices.Equal(settings, want) {
		t.Fatalf("the adapter's settings are %q, want %q", settings, want)
	}
	if !slices.Contains(got, "GIT_COMMITTER_EMAIL=1+maya@users.noreply.github.com") {
		t.Fatalf("the adapter's environment lacks the committer: %q", got)
	}

	// Without the key, or without signing, no setting is added and the owner's stays.
	for label, check := range map[string]struct {
		sign bool
		key  string
	}{"no key": {true, ""}, "no signing": {false, "/state/signing/id_ed25519"}} {
		unsigned := &linkv1.GitIdentity{Name: identity.Name, Email: identity.Email, Sign: check.sign}
		got, ok := guardEnvironment(withGitIdentity(env, unsigned, check.key), adapterLaunch{})
		if settings := gitenv.Settings(got); !ok || !slices.Equal(settings, want[:1]) {
			t.Fatalf("%s: the adapter's settings are %q", label, settings)
		}
	}
	// The client's own environment gives no settings of its own to the adapter.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.pager")
	t.Setenv("GIT_CONFIG_VALUE_0", "less")
	own, ok := guardEnvironment(withGitIdentity(nil, &linkv1.GitIdentity{Name: "M", Email: "m@example.com"}, ""), adapterLaunch{})
	if !ok || gitenv.Settings(own) != nil {
		t.Fatalf("the client's own settings reached the adapter: %q", own)
	}
}

func TestSandboxGitSettingsKeepTheSigningKeyLast(t *testing.T) {
	t.Parallel()
	planEnv := []string{"TMPDIR=/tmp", "GIT_CONFIG_COUNT=2", "GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false",
		"GIT_CONFIG_KEY_1=push.gpgSign", "GIT_CONFIG_VALUE_1=false"}
	env := gitenv.AppendConfig([]string{"PATH=/bin"}, gitenv.Setting{Key: "core.editor", Value: "vi"},
		gitenv.Setting{Key: "commit.gpgSign", Value: "true"})
	got := gitenv.Settings(sandboxGitSettings(env, planEnv, ""))
	want := []gitenv.Setting{{Key: "core.editor", Value: "vi"}, {Key: "commit.gpgSign", Value: "true"},
		{Key: "commit.gpgSign", Value: "false"}, {Key: "push.gpgSign", Value: "false"}}
	if !slices.Equal(got, want) {
		t.Fatalf("without the key: %q, want the plan's settings after the adapter's %q", got, want)
	}
	got = gitenv.Settings(sandboxGitSettings(env, planEnv, "/state/signing/id_ed25519"))
	want = append(want, signing.KeySettings("/state/signing/id_ed25519")...)
	if !slices.Equal(got, want) {
		t.Fatalf("with the key: %q, want %q", got, want)
	}
}

func TestSandboxSigningKeyShowsOnlyTheMachinesKey(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed.")
	}
	state := t.TempDir()
	identity := &linkv1.GitIdentity{Name: "M", Email: "m@example.com", Sign: true}
	if got := sandboxSigningKey(withGitIdentity([]string{}, identity, signing.KeyPath(state)), state); got != "" {
		t.Fatalf("a key that was never made is shown: %q", got)
	}
	if _, refusal := signing.MakeKey(t.Context(), state); refusal != 0 {
		t.Fatal(refusal)
	}
	if got := sandboxSigningKey(withGitIdentity([]string{}, identity, signing.KeyPath(state)), state); got != signing.KeyPath(state) {
		t.Fatalf("the machine's key is not shown: %q", got)
	}
	other := gitenv.AppendConfig([]string{}, gitenv.Setting{Key: "user.signingKey", Value: os.DevNull})
	if got := sandboxSigningKey(other, state); got != "" {
		t.Fatalf("another file named by the settings is shown: %q", got)
	}
}
