package agents

import (
	"bytes"
	"encoding/json"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"testing"
)

func TestRegistryProfileRenewalPreservesAccountLayout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		harness, agent, path string
		native               bool
		old, fresh           []byte
	}{
		{cursorHarness, cursorHarness, cursorRegistryMac, false, []byte(`{"accessToken":"fixture-original"}`), []byte(`{"accessToken":"fixture-renewal"}`)},
		{antigravityHarness, antigravityProfile.nativeRegistryID, agyScopeLinux, true, antigravityPair{[]byte("old"), []byte("scope")}.document(), antigravityPair{[]byte("new"), []byte("scope")}.document()},
	} {
		t.Run(tc.harness, func(t *testing.T) {
			t.Parallel()
			files := map[string][]byte{"settings": []byte("preserve")}
			if tc.native {
				files[antigravityToken] = []byte("old")
				files[tc.path] = []byte("scope")
			} else {
				files[tc.path] = tc.old
			}
			original, err := json.Marshal(registryhome.Document{NativeACP: tc.native, Agent: tc.agent, Files: files})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(profileSession(tc.harness, original), tc.old) {
				t.Fatal("could not read registry credentials")
			}
			fresh, err := renewedProfileDocument(tc.harness, original, tc.fresh)
			if err != nil {
				t.Fatal(err)
			}
			doc, ok := registryhome.Decode(fresh)
			if !ok || doc.Agent != tc.agent || doc.NativeACP != tc.native || len(doc.Files) != len(files) || string(doc.Files["settings"]) != "preserve" || !bytes.Equal(profileSession(tc.harness, fresh), tc.fresh) {
				t.Fatal("renewal lost the account layout")
			}
		})
	}
}

func TestRegistryAntigravityFileAccount(t *testing.T) {
	t.Parallel()
	pair := antigravityPair{token: []byte("fixture-file-account")}
	files := map[string][]byte{antigravityToken: pair.token}
	saved, err := json.Marshal(registryhome.Document{NativeACP: true, Agent: antigravityProfile.nativeRegistryID, Files: files})
	if err != nil {
		t.Fatal(err)
	}
	if got := profileSession(antigravityHarness, saved); !bytes.Equal(got, pair.document()) {
		t.Fatal("file-storage account missing from the chat profile")
	}
	home := t.TempDir()
	if err := prepareAntigravityDirectories(home); err != nil {
		t.Fatal(err)
	}
	if err := restoreAntigravityPair(home, antigravityPair{pair.token, []byte("old scope")}); err != nil {
		t.Fatal(err)
	}
	if err := restoreAntigravityPair(home, pair); err != nil {
		t.Fatal(err)
	}
	read, err := readAntigravityPair(home, antigravityConfigHome(home))
	if err != nil || len(read.scope) != 0 || !bytes.Equal(read.token, pair.token) {
		t.Fatal("restored account includes the wrong files", err)
	}
	read.token = []byte("renewed-file-account")
	fresh, err := renewedProfileDocument(antigravityHarness, saved, read.document())
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := registryhome.Decode(fresh)
	if !ok || len(doc.Files) != 1 || !bytes.Equal(doc.Files[antigravityToken], read.token) {
		t.Fatal("renewal changed the account layout")
	}
}
