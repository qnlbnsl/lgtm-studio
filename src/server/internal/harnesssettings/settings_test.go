package harnesssettings

import (
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestCheckSettings(t *testing.T) {
	t.Parallel()
	settings := &webv1.HarnessSettings{
		LeadHarness: proto.String("codex"), LeadModelId: proto.String("named"),
		Harnesses: []*webv1.HarnessDefault{{Harness: "codex", EffortId: proto.String("high")}},
	}
	got, err := checkSettings(settings)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.GetHarnesses()) != 4 || got.GetLeadModelId() != "named" {
		t.Fatalf("The defaults are incomplete: %v.", got)
	}
	for _, row := range got.GetHarnesses() {
		if row.GetRunMode() != webv1.RunMode_RUN_MODE_ACP {
			t.Fatalf("The default run mode of %s is %v.", row.GetHarness(), row.GetRunMode())
		}
		if row.GetHarness() == "codex" && row.GetEffortId() != "high" {
			t.Fatalf("The Codex effort was lost: %v.", row)
		}
	}
	settings.Harnesses[0].RunMode = webv1.RunMode_RUN_MODE_INTERACTIVE
	if _, err := checkSettings(settings); connect.CodeOf(err) != connect.CodeFailedPrecondition || err.Error() != "failed_precondition: Interactive is not available for this harness." {
		t.Fatalf("Saving Interactive for unproven Codex returned %v.", err)
	}
}
