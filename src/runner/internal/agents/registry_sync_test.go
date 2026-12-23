package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
)

// Exercise the same private login document on two independent client states.
// The registry and native homes are separate even when the account is shared.
func TestRegistryAccountDeliveryToNativeHomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		harness, agent, path string
		old, fresh           []byte
	}{
		{claudeHarness, "claude-acp", registryClaudeAuth,
			[]byte(`{"claudeAiOauth":{"accessToken":"fixture-claude-1"}}`),
			[]byte(`{"claudeAiOauth":{"accessToken":"fixture-claude-2"}}`)},
		{codexHarness, "codex-acp", registryCodexAuth, codexTestSession("first"), codexTestSession("second")},
		{cursorHarness, "cursor", cursorRegistryMac,
			[]byte(`{"accessToken":"fixture-cursor-1"}`), []byte(`{"accessToken":"fixture-cursor-2"}`)},
		{antigravityHarness, "antigravity-acp", antigravityToken, []byte("fixture-agy-1"), []byte("fixture-agy-2")},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			first, second := t.TempDir(), t.TempDir()
			fetch := func(state string, revision uint64, credential []byte) (*harnessSignIn, error) {
				t.Helper()
				doc, err := json.Marshal(registryhome.Document{Agent: tc.agent, NativeACP: tc.harness == antigravityHarness,
					Files: map[string][]byte{tc.path: credential, "unrelated": []byte("private login metadata")}})
				if err != nil {
					t.Fatal(err)
				}
				return fetchHarnessSignIn(t.Context(), &signInFetcherDouble{reply: codexSessionReply(doc, revision)}, state, tc.harness, signInTestID)
			}
			read := func(account *harnessSignIn) []byte {
				t.Helper()
				switch tc.harness {
				case claudeHarness:
					return account.ClaudeCredentials
				case antigravityHarness:
					pair, ok := decodeAntigravityPair(account.AntigravityDocument)
					if !ok || account.AntigravityRevision != account.CredentialRevision {
						t.Fatal("invalid Antigravity account revision")
					}
					return pair.token
				default:
					folder := account.CursorSession
					if tc.harness == codexHarness {
						folder = account.CodexSession
					}
					data, err := os.ReadFile(filepath.Join(folder, codexAuthName))
					if err != nil {
						t.Fatal(err)
					}
					return data
				}
			}
			receive := func(state string, revision uint64, credential []byte) *harnessSignIn {
				t.Helper()
				account, err := fetch(state, revision, credential)
				if err != nil || account.SignInID != signInTestID || account.CredentialRevision != revision || !bytes.Equal(read(account), credential) {
					t.Fatalf("account delivery failed for revision %d: %v", revision, err)
				}
				return account
			}
			source := receive(first, 1, tc.old)
			receive(second, 1, tc.old)
			current := receive(second, 2, tc.fresh)
			if tc.harness == codexHarness || tc.harness == cursorHarness {
				if _, err := fetch(second, 1, tc.old); !errors.Is(err, acpSetupFailed) {
					t.Fatal("a delayed reply reused the newer cached login for the old revision")
				}
			}
			if !bytes.Equal(read(source), tc.old) || !bytes.Equal(read(current), tc.fresh) {
				t.Fatal("a delivery changed the wrong client's credentials")
			}
			receive(first, 2, tc.fresh)
		})
	}
}
