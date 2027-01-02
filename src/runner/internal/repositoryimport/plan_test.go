package repositoryimport

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const button = "web/app.ts#Button@primary"

func occurrence(path, source string, hints ...string) *link.ImportObservation {
	return &link.ImportObservation{Path: path, Tag: "button", Shape: "same", Source: source, Hints: hints}
}
func master(key, source string, obs ...*link.ImportObservation) *link.ImportItem {
	return &link.ImportItem{Component: true, Key: key, Source: source, Observations: obs}
}
func screen(key string, obs ...*link.ImportObservation) *link.ImportItem {
	return &link.ImportItem{Key: key, Observations: obs}
}

func TestPlannedImportNestedReuse(t *testing.T) {
	const panel = "web/app.ts#Panel"
	inv := &link.ImportInventory{Items: []*link.ImportItem{
		screen("a", occurrence("0/2", panel), occurrence("0/2/0", button), occurrence("0/3", button)),
		master("panel", panel, occurrence("0", panel), occurrence("0/0", button)),
		master("button", button, occurrence("0", button)),
	}}
	inv.Items[0].Observations[2].Shape = "restyled"
	got, err := Plan(inv)
	if err != nil || len(got.Questions) != 0 || len(got.Tasks) != 3 {
		t.Fatalf("%v %v", got, err)
	}
	for i, k := range []string{"button", "panel", "a"} {
		if got.Tasks[i].Key != k || got.Tasks[i].Blocked {
			t.Fatal(got)
		}
	}
	if len(got.Tasks[1].Bindings) != 1 || len(got.Tasks[2].Bindings) != 3 || !slices.Equal(got.Tasks[2].Requires, []string{"button", "panel"}) {
		t.Fatal(got)
	}
	slices.Reverse(inv.Items)
	slices.Reverse(inv.Items[2].Observations)
	again, err := Plan(inv)
	if err != nil || !proto.Equal(got, again) {
		t.Fatalf("order changed the answer: %v %v", again, err)
	}
}
func TestPlannedImportAmbiguity(t *testing.T) {
	inv := &link.ImportInventory{Items: []*link.ImportItem{master("primary", button), master("other", "web/other.ts#Button"), screen("ready", occurrence("0/1", button))}}
	for i := 0; i < 200; i++ {
		inv.Items = append(inv.Items, screen(fmt.Sprint(i),
			occurrence("0/1", button, "other"), occurrence("0/2", "web/app.ts#Button@absent"),
			occurrence("0/3", ""), occurrence("0/4", "web/other.ts#Button")))
	}
	got, err := Plan(inv)
	if err != nil || len(got.GetQuestions()) != 3 {
		t.Fatalf("got %d questions, %v", len(got.GetQuestions()), err)
	}
	for _, q := range got.Questions {
		if len(q.Occurrences) != 200 || q.Id == "" {
			t.Fatal(q)
		}
	}
	for _, task := range got.Tasks {
		if task.Key == "primary" || task.Key == "other" || task.Key == "ready" {
			if task.Blocked {
				t.Fatal(task)
			}
			continue
		}
		if !task.Blocked || len(task.Bindings) != 1 || task.Bindings[0].Key != "other" {
			t.Fatal(task)
		}
	}
}
func TestPlannedImportCycle(t *testing.T) {
	got, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{
		master("a", "a.ts#A", occurrence("0/0", "b.ts#B")), master("b", "b.ts#B", occurrence("0/0", "a.ts#A")),
		screen("c", occurrence("0/1", "a.ts#A")), screen("ready"),
	}})
	if err != nil || len(got.GetQuestions()) != 1 || got.Questions[0].Reason != "cycle" || len(got.Questions[0].Occurrences) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	for _, task := range got.Tasks {
		if task.Blocked == (task.Key == "ready") {
			t.Fatal(task)
		}
	}
}
func TestPlannedImportRefusesMalformedEvidence(t *testing.T) {
	for _, items := range [][]*link.ImportItem{
		{screen("a"), screen("a")}, {master("a", "../x#A")}, {screen("a", occurrence("0/1", ""), occurrence("0/1", ""))},
		{screen("a", occurrence("0//1", ""))}, {nil},
	} {
		if _, err := Plan(&link.ImportInventory{Items: items}); err == nil {
			t.Fatal(items)
		}
	}
}

func TestPlannedComponentBindings(t *testing.T) {
	o := occurrence("0/0", button)
	o.Atomic = true
	inv := &link.ImportInventory{Items: []*link.ImportItem{
		master("primary", button), screen("atomic", o), screen("hints", occurrence("0/0", "", "primary")),
		screen("state", occurrence("0/0", button, "primary", "primary")),
		screen("typo", occurrence("0/0", "other.ts#Button")),
	}}
	p, err := Plan(inv)
	if err != nil || len(p.GetQuestions()) != 3 {
		t.Fatalf("%v %v", p, err)
	}
	for _, task := range p.Tasks {
		switch task.Key {
		case "primary":
			if task.Blocked {
				t.Fatal(task)
			}
		case "state":
			if task.Blocked || len(task.Bindings) != 1 {
				t.Fatal(task)
			}
		default:
			if !task.Blocked || len(task.Bindings) > 0 {
				t.Fatal(task)
			}
		}
	}
	inv.Items = append(inv.Items, master("duplicate", button))
	p, err = Plan(inv)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range p.Tasks {
		if task.Key == "state" && (!task.Blocked || len(task.Bindings) > 0) {
			t.Fatal("ambiguous source was auto-linked")
		}
	}
}

func TestImportWireLimits(t *testing.T) {
	for _, data := range [][]byte{{0x10, 2}, {0x0a, 1}, {0x0a, 2, 0x10, 2}, {0x0a, 2, 0x32, 0}, bytes.Repeat([]byte{0x0a, 0}, maxItems+1)} {
		if bounded(data) {
			t.Fatal("accepted malformed, unknown or excessive fields")
		}
	}
}

func TestRepeatedContainersAndNestedSourceChanges(t *testing.T) {
	// A bare layout wrapper does not warrant an investigation. A repeated
	// region containing controls does, even when the site uses plain divs.
	region := func(key string) *link.ImportItem {
		return screen(key,
			&link.ImportObservation{Path: "0/1", Tag: "div", Shape: "region"},
			occurrence("0/1/1", button), occurrence("0/1/2", button),
			&link.ImportObservation{Path: "0/2", Tag: "div", Shape: "wrapper"})
	}
	p, err := Plan(&link.ImportInventory{Items: []*link.ImportItem{region("a"), region("b"), master("action", button)}})
	if err != nil || len(p.GetQuestions()) != 1 || len(p.Questions[0].Occurrences) != 2 {
		t.Fatalf("%v %v", p, err)
	}
	for _, o := range p.Questions[0].Occurrences {
		if o.Path != "0/1" {
			t.Fatal(o)
		}
	}
	const panel = "panel.ts#Panel"
	p, err = Plan(&link.ImportInventory{Items: []*link.ImportItem{
		master("panel", panel, occurrence("0/0", button)), master("action", button),
		master("secondary", "web/app.ts#Button@secondary"),
		screen("changed", occurrence("0/1", panel), occurrence("0/1/0", "web/app.ts#Button@secondary")),
	}})
	if err != nil || len(p.GetQuestions()) != 1 || p.Questions[0].Reason != "nested-source" {
		t.Fatalf("%v %v", p, err)
	}
}

func TestLateMasterLookup(t *testing.T) {
	root := occurrence("0", button)
	root.Anchors = []string{"component:button"}
	master := CapturePlan{Observations: []*link.ImportObservation{root}}
	master.indexOccurrences(true)
	copy := proto.CloneOf(root)
	copy.Path = "0/1"
	copy.Source = ""
	page := CapturePlan{Observations: []*link.ImportObservation{copy}}
	page.indexOccurrences(false)
	if len(page.Watches) != 2 || !slices.ContainsFunc(page.Watches, func(w string) bool { return slices.Contains(master.Defines, w) }) {
		t.Fatal(master.Defines, page.Watches)
	}
	linked := CapturePlan{Script: &link.UiPageScript{Instances: []*link.UiInstance{{Path: copy.Path}}}, Observations: page.Observations}
	linked.indexOccurrences(false)
	if !slices.Equal(linked.Watches, page.Watches) {
		t.Fatal("linked occurrence lost its evidence", linked.Watches, page.Watches)
	}
}
