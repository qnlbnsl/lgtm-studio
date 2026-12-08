package signing

import (
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/gitenv"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// IdentityNames are the variables through which a commit carries its author and committer.
var IdentityNames = []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL"}

// KeySettings are the settings of Git that sign commits and tags with the SSH key at keyPath. They
// name ssh-keygen as the signing program, so a program that the user's own settings name for
// another key does not take part.
func KeySettings(keyPath string) []gitenv.Setting {
	return []gitenv.Setting{
		{Key: "gpg.format", Value: "ssh"},
		{Key: "gpg.ssh.program", Value: "ssh-keygen"},
		{Key: "user.signingKey", Value: keyPath},
		{Key: "commit.gpgSign", Value: "true"},
		{Key: "tag.gpgSign", Value: "true"},
	}
}

// IdentityEnvironment returns a copy of env in which Git records the identity as the author and
// committer of a commit, through GIT_AUTHOR_* and GIT_COMMITTER_*, and signs commits and tags with
// the machine's signing key when the identity asks for signing and keyPath names the key, through
// GIT_CONFIG_COUNT after any settings env holds already. The owner decided on 2026-12-07 that
// Studio's commits are signed through the environment, not the repository's settings, so a folder
// that the person added keeps its own settings. A nil identity returns env unchanged; a nil env
// means the client's own environment.
func IdentityEnvironment(env []string, identity *linkv1.GitIdentity, keyPath string) []string {
	if identity == nil {
		return env
	}
	values := []string{identity.GetName(), identity.GetEmail(), identity.GetName(), identity.GetEmail()}
	result := gitenv.AppendConfig(env)
	kept := result[:0]
	for _, entry := range result {
		if !hasName(entry, IdentityNames) {
			kept = append(kept, entry)
		}
	}
	for i, name := range IdentityNames {
		kept = append(kept, name+"="+values[i])
	}
	if identity.GetSign() && keyPath != "" {
		kept = gitenv.AppendConfig(kept, KeySettings(keyPath)...)
	}
	return kept
}

func hasName(entry string, names []string) bool {
	for _, name := range names {
		if len(entry) > len(name) && entry[len(name)] == '=' && entry[:len(name)] == name {
			return true
		}
	}
	return false
}
