package mockups

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestUIQueuePriority(t *testing.T) {
	master := func(key string) agentactions.UIState {
		return agentactions.UIState{Key: key, Script: &pb.UiPageScript{Selector: "button"}}
	}
	page := func(key, dep string) agentactions.UIState {
		return agentactions.UIState{Key: key, Script: &pb.UiPageScript{Instances: []*pb.UiInstance{{Key: dep}}}}
	}
	batch := func(team string, states ...agentactions.UIState) *uiCandidate {
		return &uiCandidate{ready: true, uiList: uiList{project: "p", role: "team_lead", team: team, input: agentactions.UIList{States: states}}}
	}
	masters := map[uiDependency]uiMaster{{"p", "bar"}: {team: "components"}, {"p", "nav"}: {team: "nav-team"}}
	ordinary := batch("misc", master("button"))
	producer := batch("components", master("bar"))
	nav := batch("nav-team", master("nav"))
	w1 := batch("one", page("A", "bar"), page("B", "bar"), page("C", "nav"))
	w2 := batch("two", page("D", "nav"))
	queue := []*uiCandidate{ordinary, w1, w2, producer, nav}
	if got := chooseUIList(queue, masters, nil, 0); got != &nav.uiList {
		t.Fatal("two teams outrank repeated use by one team")
	}
	if got := chooseUIList(queue, masters, nil, 3); got != &ordinary.uiList {
		t.Fatal("unrelated team starved")
	}
	nav.ready = false
	if got := chooseUIList(queue, masters, nil, 0); got != &producer.uiList {
		t.Fatal("delayed master blocked independent components")
	}
	nav.staged = 1
	nav.ready = true
	if got := chooseUIList(queue, masters, nil, 3); got != &nav.uiList {
		t.Fatal("staged recovery lost priority")
	}
	split := batch("one", page("A", "ready"), page("B", "bar"))
	producer.ready = false
	if got := chooseUIList([]*uiCandidate{split, producer}, masters, nil, 0); got != &split.uiList || got.boundary != 1 {
		t.Fatal("wave crossed a dependency boundary")
	}
	other := batch("one", page("A", "bar"))
	other.project = "other"
	if got := chooseUIList([]*uiCandidate{other, producer}, masters, nil, 0); got != &other.uiList {
		t.Fatal("another project blocked this one")
	}
	saved := map[uiDependency]*pb.UiPageScript{{"p", "A"}: w1.input.States[0].Script}
	check := batch("one", agentactions.UIState{Key: "A"})
	if got := chooseUIList([]*uiCandidate{check, producer}, masters, saved, 0); got != nil {
		t.Fatal("stored script dependency ignored")
	}

	old := batch("components", page("P", "bar"), master("bar"))
	old.progress.Started = true
	if got := chooseUIList([]*uiCandidate{old}, masters, nil, 1); got != &old.uiList {
		t.Fatal("started batch blocked on its own later master")
	}
	old.input.States[0] = page("P", "nav")
	otherOld := batch("nav-team", page("S", "bar"), master("nav"))
	otherOld.touched = true
	if got := chooseUIList([]*uiCandidate{old, otherOld}, masters, nil, 1); got == nil {
		t.Fatal("started batches deadlocked on each other's later masters")
	}

	producer.held = true
	masters[uiDependency{"p", "bar"}] = uiMaster{team: "components", passed: true}
	if got := chooseUIList([]*uiCandidate{check, producer}, masters, saved, 0); got != &check.uiList {
		t.Fatal("paused recheck blocked an already valid master")
	}
}
