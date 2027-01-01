package repositoryimport

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func anchored(path, token string, hints ...string) *link.ImportObservation {
	o := occurrence(path, "", hints...)
	if token != "" {
		o.Anchors = []string{"css:" + strings.Repeat(token, 64)}
	}
	return o
}

func TestAdapterGroundsStylesInCheckedDefinitions(t *testing.T) {
	root := master("save", button, anchored("0", "a"))
	run := func(obs *link.ImportObservation, others ...*link.ImportItem) *link.ImportPlan {
		t.Helper()
		items := append([]*link.ImportItem{screen("page", obs), root}, others...)
		p, err := Plan(&link.ImportInventory{Items: items})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	task := func(p *link.ImportPlan) *link.ImportTask {
		for _, task := range p.Tasks {
			if task.Key == "page" {
				return task
			}
		}
		t.Fatal("page not planned")
		return nil
	}
	page := anchored("0/2", "a")
	planned := task(run(page))
	if planned.Blocked || len(planned.Bindings) != 1 {
		t.Fatal(planned)
	}
	binding := planned.Bindings[0]
	if binding.Key != "save" || binding.Source != button || binding.Anchor != page.Anchors[0] || page.Source != "" {
		t.Fatal(binding, page)
	}
	hinted := task(run(anchored("0/2", "a", "save")))
	if !proto.Equal(planned, hinted) {
		t.Fatal(hinted)
	}
	for _, o := range []*link.ImportObservation{anchored("0/2", "b"), anchored("0/2", ""), anchored("0/2", "a", "another")} {
		if p := task(run(o)); !p.Blocked || len(p.Bindings) != 0 {
			t.Fatal(p)
		}
	}
	other := master("other", "src/Other.ts#Button", anchored("0", "a"))
	// A shared definition still needs the explicit selector when the same
	// element also has an unambiguous style. Preserve it for every replay.
	unique := anchored("0", "b").Anchors[0]
	root.Observations[0].Anchors = append(root.Observations[0].Anchors, unique)
	both := anchored("0/2", "a", "save")
	both.Anchors = append(both.Anchors, unique)
	if p := task(run(both, other)); p.Blocked || len(p.Bindings) != 1 || p.Bindings[0].Anchor != "mapping" {
		t.Fatal(p)
	}
	if p := task(run(page, other)); !p.Blocked || len(p.Bindings) != 0 {
		t.Fatal(p)
	}
	if p := task(run(anchored("0/2", "a", "save"), other)); p.Blocked || len(p.Bindings) != 1 {
		t.Fatal(p)
	}
}

func TestAdapterExactMappingNeedsCheckedShapeAndSource(t *testing.T) {
	for _, root := range []*link.ImportItem{master("save", button), master("save", "", anchored("0", "")), master("save", button, anchored("0", ""))} {
		o := anchored("0/1", "", "save")
		p, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{root, screen("page", o)}})
		if err != nil {
			t.Fatal(err)
		}
		want := root.Source != "" && len(root.Observations) > 0
		for _, task := range p.Tasks {
			if task.Key == "page" && ((len(task.Bindings) == 1) != want || task.Blocked == want) {
				t.Fatal(root, task)
			}
		}
	}
}
