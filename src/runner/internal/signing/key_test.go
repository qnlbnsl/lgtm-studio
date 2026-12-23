package signing

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/gitenv"
)

func needKeygen(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed.")
	}
}

func TestMakeKeyMakesOneKeyAndReusesIt(t *testing.T) {
	t.Parallel()
	needKeygen(t)
	state := t.TempDir()
	if ReadyKey(state) != "" {
		t.Fatal("A key is ready before it was made.")
	}
	first, refusal := MakeKey(t.Context(), state)
	if refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED || !strings.HasPrefix(first, "ssh-ed25519 ") ||
		strings.Count(first, " ") != 1 {
		t.Fatalf("MakeKey = %q, %s; want an Ed25519 public key without a comment", first, refusal)
	}
	path := KeyPath(state)
	if ReadyKey(state) != path {
		t.Fatal("The made key is not ready.")
	}
	for file, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(file)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("%s has the mode %v, want %v (%v)", file, info.Mode().Perm(), want, err)
		}
	}
	public, err := os.ReadFile(path + ".pub")
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(public)), " "+KeyComment) {
		t.Fatalf("The public file %q has no comment %q: %v", public, KeyComment, err)
	}
	second, refusal := MakeKey(t.Context(), state)
	if refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED || second != first {
		t.Fatalf("A second call returned %q, %s; want the same key", second, refusal)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{keyName, keyName + ".pub"}) {
		t.Fatalf("The key folder holds %q.", names)
	}
}

func TestMakeKeyRefusals(t *testing.T) {
	t.Parallel()
	needKeygen(t)
	state := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(KeyPath(state)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(KeyPath(state), []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, refusal := MakeKey(t.Context(), state); refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_READABLE {
		t.Fatalf("A broken key: %s, want NOT_READABLE", refusal)
	}
	if err := os.Chmod(KeyPath(state), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, refusal := MakeKey(t.Context(), state); refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_READABLE || ReadyKey(state) != "" {
		t.Fatalf("A key that others can read: %s, want NOT_READABLE", refusal)
	}
	if _, refusal := MakeKey(t.Context(), "relative"); refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_FAILED {
		t.Fatalf("A relative state folder: %s, want FAILED", refusal)
	}
	if os.Geteuid() != 0 {
		locked := t.TempDir()
		if err := os.Chmod(locked, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
		if _, refusal := MakeKey(t.Context(), locked); refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_NOT_WRITABLE {
			t.Fatalf("A state folder that cannot be written: %s, want NOT_WRITABLE", refusal)
		}
	}
}

func TestIdentityEnvironment(t *testing.T) {
	t.Parallel()
	identity := &linkv1.GitIdentity{Name: "Octo Cat", Email: "octo@example.com", Sign: true}
	env := []string{"PATH=/bin", "GIT_AUTHOR_NAME=Old", "GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false"}
	got := IdentityEnvironment(env, identity, "/state/signing/id_ed25519")
	want := []string{"PATH=/bin", "GIT_CONFIG_KEY_0=commit.gpgSign", "GIT_CONFIG_VALUE_0=false",
		"GIT_AUTHOR_NAME=Octo Cat", "GIT_AUTHOR_EMAIL=octo@example.com",
		"GIT_COMMITTER_NAME=Octo Cat", "GIT_COMMITTER_EMAIL=octo@example.com",
		"GIT_CONFIG_KEY_1=gpg.format", "GIT_CONFIG_VALUE_1=ssh",
		"GIT_CONFIG_KEY_2=gpg.ssh.program", "GIT_CONFIG_VALUE_2=ssh-keygen",
		"GIT_CONFIG_KEY_3=user.signingKey", "GIT_CONFIG_VALUE_3=/state/signing/id_ed25519",
		"GIT_CONFIG_KEY_4=commit.gpgSign", "GIT_CONFIG_VALUE_4=true",
		"GIT_CONFIG_KEY_5=tag.gpgSign", "GIT_CONFIG_VALUE_5=true", "GIT_CONFIG_COUNT=6"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// Without signing, or without the key, only the identity changes.
	for label, check := range map[string]struct {
		sign bool
		key  string
	}{"signing off": {false, "/state/signing/id_ed25519"}, "no key": {true, ""}} {
		unsigned := &linkv1.GitIdentity{Name: identity.Name, Email: identity.Email, Sign: check.sign}
		got := IdentityEnvironment([]string{"PATH=/bin"}, unsigned, check.key)
		if _, ok := gitenv.Lookup(got, "GIT_CONFIG_COUNT"); ok || !slices.Contains(got, "GIT_AUTHOR_NAME=Octo Cat") {
			t.Fatalf("%s: got %q; want only the identity", label, got)
		}
	}
	if got := IdentityEnvironment(env, nil, "/k"); !slices.Equal(got, env) {
		t.Fatalf("A nil identity changed the environment: %q", got)
	}
}

// TestSignedCommitVerifies makes the key, commits with the environment of a signed identity, and
// verifies the signature with Git against an allowed signers file.
func TestSignedCommitVerifies(t *testing.T) {
	t.Parallel()
	needKeygen(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed.")
	}
	state := t.TempDir()
	public, refusal := MakeKey(t.Context(), state)
	if refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED {
		t.Fatal(refusal)
	}
	home := t.TempDir()
	repo := t.TempDir()
	allowed := filepath.Join(home, "allowed_signers")
	if err := os.WriteFile(allowed, []byte("octo@example.com "+public+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The user's own settings sign with another program, which the environment replaces.
	config := "[gpg \"ssh\"]\n\tprogram = /nonexistent/signer\n\tallowedSignersFile = " + allowed + "\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	base := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
	run := func(env []string, args ...string) string {
		t.Helper()
		cmd := exec.Command(git, args...)
		cmd.Dir, cmd.Env = repo, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run(base, "init", "-q", "-b", "main")
	env := IdentityEnvironment(base, &linkv1.GitIdentity{Name: "Octo Cat", Email: "octo@example.com", Sign: true}, ReadyKey(state))
	run(env, "commit", "-q", "--allow-empty", "-m", "Signed by Studio")
	// Git verifies with ssh-keygen, as the environment of the commit names it.
	verify := gitenv.AppendConfig(base, gitenv.Setting{Key: "gpg.ssh.program", Value: "ssh-keygen"})
	shown := run(verify, "log", "-1", "--show-signature", "--format=%an <%ae> %G?")
	if !strings.Contains(shown, `Good "git" signature for octo@example.com`) || !strings.Contains(shown, "Octo Cat <octo@example.com> G") {
		t.Fatalf("The commit is not signed by the machine's key:\n%s", shown)
	}
	if strings.Contains(run(base, "config", "--local", "--list"), "signingkey") {
		t.Fatal("Signing changed the repository's own settings.")
	}
}
