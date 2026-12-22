package signins

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestPublicSignInShowsCurrentMachineDescription(t *testing.T) {
	t.Parallel()
	description := &webv1.HarnessDescription{
		SignedIn: true,
		Models:   []*webv1.HarnessModel{{Id: "account-model"}},
	}
	data, err := proto.Marshal(description)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                                                   string
		registryID                                             string
		state                                                  string
		documentRevision, sessionRevision, descriptionRevision int64
		shown                                                  bool
	}{
		{name: "native check", state: "works", shown: true},
		{name: "native refusal", state: "refused"},
		{name: "registry current", registryID: "registry", state: "works", documentRevision: 3, sessionRevision: 3, descriptionRevision: 3, shown: true},
		{name: "registry stale description", registryID: "registry", state: "works", documentRevision: 3, sessionRevision: 3, descriptionRevision: 2},
		{name: "registry stale session", registryID: "registry", state: "works", documentRevision: 3, sessionRevision: 2, descriptionRevision: 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			account := record{harness: HarnessClaude, enabled: true, hasToken: true, registryID: tc.registryID, documentRevision: tc.documentRevision}
			const machine = "machine"
			report := machineRow{state: tc.state, description: data, sessionRevision: tc.sessionRevision, descriptionRevision: tc.descriptionRevision}
			got := publicSignIn(account, []string{machine}, map[string]machineRow{machine: report}).Machines[0].GetDescription()
			if tc.shown {
				if !proto.Equal(got, description) {
					t.Fatalf("published description = %v, want %v", got, description)
				}
			} else if got != nil {
				t.Fatalf("published description = %v, want none", got)
			}
		})
	}
}
