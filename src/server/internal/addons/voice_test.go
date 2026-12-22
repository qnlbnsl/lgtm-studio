package addons

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault/vaulttest"
	"google.golang.org/protobuf/proto"
)

type voiceVault map[string]string

func (v voiceVault) ReadSecret(_ context.Context, name string) ([]byte, bool, error) {
	value, found := v[name]
	return []byte(value), found, nil
}
func (v voiceVault) WriteSecret(_ context.Context, name string, value []byte) error {
	v[name] = string(value)
	return nil
}
func (v voiceVault) DeleteSecret(_ context.Context, name string) error {
	delete(v, name)
	return nil
}
func (v voiceVault) Probe(context.Context) error { return nil }
func (v voiceVault) Close()                      {}

func installVoice(t *testing.T, s *Service, id string) {
	t.Helper()
	ctx := t.Context()
	plan, err := s.AddAddon(ctx, connect.NewRequest(&web.AddAddonRequest{Id: id}))
	requireOK(t, err)
	p := plan.Msg.Staged
	if p.GetDigest() == "" || !slices.Contains(p.NewPermissions, "microphone") ||
		!slices.Contains(p.NewPermissions, "conversation.read") || !slices.Contains(p.NewPermissions, "agents.message") ||
		len(p.NewNetwork) != 1 || !slices.Contains(p.KeysNeeded, id) || catalogFor(t, s).find(id).Installed != nil {
		t.Fatal("missing voice consent", p)
	}
	_, err = s.AddAddon(ctx, connect.NewRequest(&web.AddAddonRequest{Id: id, Approve: proto.String(p.Digest)}))
	requireOK(t, err)
	installed := catalogFor(t, s).find(id).Installed
	if installed.GetEffective() != "needs_key" || installed.GetRunsOn().GetWhere() != "server" {
		t.Fatal("voice installation with no key", installed)
	}
	if _, _, _, err = s.VoiceSession(ctx, id, "studio", "", "", ""); err == nil {
		t.Fatal("voice opened without key")
	}
	_, err = s.SaveAddonKey(ctx, connect.NewRequest(&web.SaveAddonKeyRequest{Id: id, Value: "private-key-for-test"}))
	requireOK(t, err)
}

// Unlike the in-memory vault, the OpenBao fixture checks the server's policy.
func TestVoiceKeyWithScopedStorage(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	addr, file := vaulttest.Start(t, [32]byte{})
	client, err := vault.Open(addr, file, false)
	requireOK(t, err)
	t.Cleanup(client.Close)
	s := openCatalog(t, filepath.Join(t.TempDir(), "voice.db"))
	s.secrets = client
	for _, id := range []string{"studio-chatgpt-voice", "studio-grok-voice"} {
		installVoice(t, s, id)
		first := catalogFor(t, s).Keys[id]
		if value, ok, err := client.ReadSecret(ctx, first); err != nil || !ok || string(value) != "private-key-for-test" {
			t.Fatal("the installed provider key could not be read")
		}
		_, err = s.SaveAddonKey(ctx, connect.NewRequest(&web.SaveAddonKeyRequest{Id: id, Value: "replacement-for-test"}))
		requireOK(t, err)
		second := catalogFor(t, s).Keys[id]
		_, key, _, err := s.VoiceSession(ctx, id, "studio", "", "", "")
		requireOK(t, err)
		if first == second || key != "replacement-for-test" {
			t.Fatal("rotation must save the new value under a fresh name")
		}
		if _, ok, err := client.ReadSecret(ctx, first); err != nil || ok {
			t.Fatal("retired add-on key was not removed")
		}
		_, err = s.RemoveAddonKey(ctx, connect.NewRequest(&web.RemoveAddonKeyRequest{Id: id}))
		requireOK(t, err)
		if _, ok, err := client.ReadSecret(ctx, second); err != nil || ok {
			t.Fatal("removed add-on key is still present")
		}
	}
}

func TestVoiceCatalogAndRevocation(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"studio-chatgpt-voice", "studio-grok-voice"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			s := openCatalog(t, filepath.Join(t.TempDir(), "voice.db"))
			ctx := t.Context()
			vault := voiceVault{}
			s.secrets = vault
			installVoice(t, s, id)
			a := catalogFor(t, s).find(id)
			if a.Manifest.Kind != "voice" || len(a.Manifest.Provides.Composer) != 1 || !a.Manifest.Provides.Composer[0].Speaks || a.Installed.Effective != "on" {
				t.Fatal("missing voice control", a)
			}
			voice, key, rev, err := s.VoiceSession(ctx, id, "studio", "", "", "")
			requireOK(t, err)
			if voice != VoiceNames(id)[0] || key != "private-key-for-test" || !s.VoiceActive(ctx, id, rev) || rev == "" ||
				strings.Contains(catalogFor(t, s).catalog.String(), key) || strings.Contains(rev, key) {
				t.Fatal("voice did not use private credential")
			}
			if _, _, _, err = s.VoiceSession(ctx, "studio-mcp", "studio", "", "", ""); err == nil || s.VoiceActive(ctx, "studio-mcp", rev) {
				t.Fatal("non-voice provider accepted")
			}
			_, err = s.SaveAddonKey(ctx, connect.NewRequest(&web.SaveAddonKeyRequest{Id: id, Value: "new-private-key"}))
			requireOK(t, err)
			if s.VoiceActive(ctx, id, rev) || len(vault) != 1 {
				t.Fatal("old key still active")
			}
			_, _, rev, err = s.VoiceSession(ctx, id, "studio", "", "", "")
			requireOK(t, err)
			_, err = s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: id}))
			requireOK(t, err)
			if s.VoiceActive(ctx, id, rev) {
				t.Fatal("disabled provider still active")
			}
			restart, err := s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: id, On: true}))
			requireOK(t, err)
			_, err = s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: id, On: true, Approve: proto.String(restart.Msg.Staged.Digest)}))
			requireOK(t, err)
			if s.VoiceActive(ctx, id, rev) {
				t.Fatal("old call resumed after reactivation")
			}
			_, _, rev, err = s.VoiceSession(ctx, id, "studio", "", "", "")
			requireOK(t, err)
			_, err = s.RemoveAddon(ctx, connect.NewRequest(&web.RemoveAddonRequest{Id: id}))
			requireOK(t, err)
			if s.VoiceActive(ctx, id, rev) || len(vault) != 0 {
				t.Fatal("removed provider kept access")
			}
		})
	}
}

func TestVoiceAssignmentPersistsByLead(t *testing.T) {
	t.Parallel()
	const id = "studio-chatgpt-voice"
	path := filepath.Join(t.TempDir(), "voice.db")
	s := openCatalog(t, path)
	vault := voiceVault{}
	s.secrets = vault
	installVoice(t, s, id)
	names := VoiceNames(id)
	want := func(level, identity, requested, previous, expected string) {
		t.Helper()
		got, _, _, err := s.VoiceSession(t.Context(), id, level, identity, requested, previous)
		requireOK(t, err)
		if got != expected {
			t.Fatalf("%s %s: got %q, want %q", level, identity, got, expected)
		}
	}
	want("studio", "one", "", "", names[0])
	want("repository", "a", "", "", names[1])
	want("repository", "b", "", "", names[2])
	want("project", "a", "", names[1], names[2])
	want("team", "a", "", names[1], names[2])
	want("team", "b", "", "", names[2])
	want("team", "b", names[4], "", names[4])
	s.db.Close()
	s = openCatalog(t, path)
	s.secrets = vault
	want("team", "a", "", "", names[1])
	want("team", "b", "", "", names[4])
	want("team", "c", "", "", names[3])
	want("project", "a", "", "", names[1])
	want("project", "b", "", "", names[2])
	want("project", "b", names[4], "", names[4])
	want("project", "b", "", "", names[4])
	want("repository", "c", "", "", names[3])
	want("studio", "two", names[3], "", names[3])
	want("studio", "one", "", "", names[3])
	if _, _, _, err := s.VoiceSession(t.Context(), id, "project", "b", "invalid", ""); err == nil {
		t.Fatal("accepted invalid selection")
	}
	want("project", "b", "", "", names[4])
}

func TestVoiceReplacement(t *testing.T) {
	t.Parallel()
	var choices voiceChoices
	pick := func(names []string, id, previous, expected string) {
		t.Helper()
		got, err := choices.choose(names, "project", id, "", previous)
		requireOK(t, err)
		if got != expected {
			t.Fatalf("got %s, want %s", got, expected)
		}
	}
	pick([]string{"a", "b", "c"}, "first", "", "b")
	pick([]string{"a", "c", "b"}, "first", "", "b")
	pick([]string{"a", "c"}, "first", "", "c")
	pick([]string{"a", "b", "c"}, "first", "", "c")
	pick([]string{"a", "b", "c"}, "second", "", "b")
	pick([]string{"a", "b", "c"}, "third", "", "c")
	pick([]string{"a", "b", "c"}, "fourth", "", "b")
	pick([]string{"a"}, "first", "a", "a")
}

func TestVoiceConcurrentFirstUse(t *testing.T) {
	t.Parallel()
	const id = "studio-grok-voice"
	ctx := t.Context()
	s := openCatalog(t, filepath.Join(t.TempDir(), "voice.db"))
	s.secrets = voiceVault{}
	installVoice(t, s, id)
	names := VoiceNames(id)
	names[1] = "modified"
	names = VoiceNames(id)
	if names[1] == "modified" {
		t.Fatal("caller changed the provider's voice list")
	}
	type result struct {
		voice string
		err   error
	}
	responses := make(chan result, 2)
	for range 2 {
		go func() {
			voice, _, _, err := s.VoiceSession(ctx, id, "project", "one", "", "")
			responses <- result{voice, err}
		}()
	}
	for range 2 {
		r := <-responses
		requireOK(t, r.err)
		if r.voice != names[1] {
			t.Fatal("two devices disagreed on the first assignment")
		}
	}
	voice, _, _, err := s.VoiceSession(ctx, id, "project", "two", "", "")
	requireOK(t, err)
	if voice != names[2] {
		t.Fatal("concurrent calls advanced the rotation twice")
	}
}

type revokeDuringVoiceRead struct {
	voiceVault
	onRead func()
}

func (v revokeDuringVoiceRead) ReadSecret(ctx context.Context, ref string) ([]byte, bool, error) {
	v.onRead()
	return v.voiceVault.ReadSecret(ctx, ref)
}

func TestVoiceRevocationDuringFirstKeyRead(t *testing.T) {
	t.Parallel()
	const id = "studio-chatgpt-voice"
	ctx := t.Context()
	s := openCatalog(t, filepath.Join(t.TempDir(), "voice.db"))
	vault := voiceVault{}
	s.secrets = vault
	installVoice(t, s, id)
	s.secrets = revokeDuringVoiceRead{vault, func() {
		_, err := s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: id}))
		requireOK(t, err)
		restart, err := s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: id, On: true}))
		requireOK(t, err)
		_, err = s.SetAddonOn(ctx, connect.NewRequest(&web.SetAddonOnRequest{Id: id, On: true, Approve: proto.String(restart.Msg.Staged.Digest)}))
		requireOK(t, err)
	}}
	_, key, rev, err := s.VoiceSession(ctx, id, "studio", "", "", "")
	if err == nil || key != "" || rev != "" {
		t.Fatal("a call that lost the owner's consent during setup must start over")
	}
}
