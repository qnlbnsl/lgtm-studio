package repositoryimport

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A single reply maps one control and explains its identical native sibling.
func TestMapAndExplainSiblingsTogether(t *testing.T) {
	root := master("save", button, occurrence("0", button))
	req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{root, screen("page")}}
	req.Inventory[1].Declaration = &link.UiItem{SourcePath: "src/Form.tsx", Route: "/", State: "input"}
	raw := `{"spec":{"children":[{"occurrence":"0/0"},{"occurrence":"0/1"}]},"observations":[{"path":"0/0","tag":"button","shape":"same"},{"path":"0/1","tag":"button","shape":"same"}]}`
	plan, err := ResolveCapture(req, []byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if !plan.Blocked || len(plan.Questions) != 1 || len(plan.Questions[0].Occurrences) != 2 {
		t.Fatal("missing group", plan)
	}
	req.Capture.Instances = []*link.UiInstance{{Selector: "#save", Key: "save"}}
	req.Capture.NonComponents = []*link.UiNonComponent{{Path: "0/0", Question: plan.Questions[0].Id, Reason: "Native button declared in the form."}}
	hinted := `{"spec":{"children":[{"occurrence":"0/0"},{"occurrence":"0/1"}]},"matches":{"0/1":[0]},"observations":[{"path":"0/0","tag":"button","shape":"same"},{"path":"0/1","tag":"button","shape":"same","hints":["save"]}]}`
	plan, err = ResolveCapture(req, []byte(hinted))
	if err != nil {
		t.Fatal(err)
	}
	if plan.Blocked || len(plan.Script.Instances) != 1 || plan.Script.Instances[0].Path != "0/1" {
		t.Fatal("both correct answers refused: ", plan.Explanation)
	}
}

func TestExplainAndAnswerUncertainMatches(t *testing.T) {
	for _, reason := range []string{"ambiguous-anchor", "incompatible-structure"} {
		t.Run(reason, func(t *testing.T) {
			first := master("first", button, anchored("0", "a"))
			req := &link.HttpExchange{ItemKey: "page", Capture: &link.UiPageScript{Route: "/"}, Inventory: []*link.ImportItem{first, screen("page")}}
			if reason == "ambiguous-anchor" {
				req.Inventory = append(req.Inventory, master("second", "src/Other.tsx#Button", anchored("0", "a")))
			} else {
				first.Observations[0].Shape = "different"
			}
			raw := []byte(`{"spec":{"children":[{"occurrence":"0/0"}]},"observations":[{"path":"0/0","tag":"button","shape":"same","anchors":["` + evidenceToken("css", "a") + `"]}]}`)
			plan, err := ResolveCapture(req, raw)
			if err != nil || !plan.Blocked || len(plan.Questions) != 1 || plan.Questions[0].Reason != reason || !strings.Contains(plan.Explanation, "Path 0/0") || !strings.Contains(plan.Explanation, plan.Questions[0].Id) {
				t.Fatal(err, plan)
			}
			req.Capture.NonComponents = []*link.UiNonComponent{{Path: "0/0", Question: plan.Questions[0].Id, Reason: "This form declares its own native control."}}
			plan, err = ResolveCapture(req, raw)
			if err != nil || plan.Blocked || len(plan.Script.Instances) != 0 {
				t.Fatal(err, plan)
			}
			req.Inventory = append(req.Inventory, master("third", "src/Third.tsx#Button", anchored("0", "a")))
			plan, err = ResolveCapture(req, raw)
			if err != nil || !plan.Blocked {
				t.Fatal("new evidence reused the prior answer", plan, err)
			}
		})
	}
}
