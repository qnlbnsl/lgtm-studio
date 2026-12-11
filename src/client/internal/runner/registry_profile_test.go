package runner

import (
	"bytes"
	"encoding/json"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"testing"
)

func TestRegistryProfileRenewalPreservesAccountLayout(t *testing.T) {
	for _, tc := range []struct {
		harness, agent, path string
		native               bool
		old, fresh           []byte
	}{
		{cursorHarness, cursorHarness, cursorRegistryMac, false, []byte(`{"accessToken":"fixture-original"}`), []byte(`{"accessToken":"fixture-renewal"}`)},
		{antigravityHarness, antigravityProfile.nativeRegistryID, agyScopeLinux, true, antigravityPair{[]byte("old"), []byte("scope")}.document(), antigravityPair{[]byte("new"), []byte("scope")}.document()},
	} {
		t.Run(tc.harness, func(t *testing.T) {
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
