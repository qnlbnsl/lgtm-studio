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
	if got := chooseUIList(queue, masters, nil, at(0)); got != &nav.uiList {
		t.Fatal("two teams outrank repeated use by one team")
	}
	if got := chooseUIList(queue, masters, nil, at(3)); got != &ordinary.uiList {
		t.Fatal("unrelated team starved")
	}
	nav.ready = false
	if got := chooseUIList(queue, masters, nil, at(0)); got != &producer.uiList {
		t.Fatal("delayed master blocked independent components")
	}
	nav.staged = 1
	nav.ready = true
	if got := chooseUIList(queue, masters, nil, at(3)); got != &nav.uiList {
		t.Fatal("staged recovery lost priority")
	}
	split := batch("one", page("A", "ready"), page("B", "bar"))
	producer.ready = false
	if got := chooseUIList([]*uiCandidate{split, producer}, masters, nil, at(0)); got != &split.uiList || got.boundary != 1 {
		t.Fatal("wave crossed a dependency boundary")
	}
	other := batch("one", page("A", "bar"))
	other.project = "other"
	if got := chooseUIList([]*uiCandidate{other, producer}, masters, nil, at(0)); got != &other.uiList {
		t.Fatal("another project blocked this one")
	}
	saved := map[uiDependency]*pb.UiPageScript{{"p", "A"}: w1.input.States[0].Script}
	check := batch("one", agentactions.UIState{Key: "A"})
	if got := chooseUIList([]*uiCandidate{check, producer}, masters, saved, at(0)); got != nil {
		t.Fatal("stored script dependency ignored")
	}

	old := batch("components", page("P", "bar"), master("bar"))
	old.progress.Started = true
	if got := chooseUIList([]*uiCandidate{old}, masters, nil, at(1)); got != &old.uiList {
		t.Fatal("started batch blocked on its own later master")
	}
	old.input.States[0] = page("P", "nav")
	otherOld := batch("nav-team", page("S", "bar"), master("nav"))
	otherOld.touched = true
	if got := chooseUIList([]*uiCandidate{old, otherOld}, masters, nil, at(1)); got == nil {
		t.Fatal("started batches deadlocked on each other's later masters")
	}

	producer.held = true
	masters[uiDependency{"p", "bar"}] = uiMaster{team: "components", passed: true}
	if got := chooseUIList([]*uiCandidate{check, producer}, masters, saved, at(0)); got != &check.uiList {
		t.Fatal("paused recheck blocked an already valid master")
	}
}

// at answers that every project took this many turns.
func at(turns int64) func(string) int64 { return func(string) int64 { return turns } }

// A large import whose components many teams wait for never holds up a small import.
func TestUIQueueProjectsTakeTurns(t *testing.T) {
	list := func(project, team string, state agentactions.UIState) *uiCandidate {
		return &uiCandidate{ready: true, uiList: uiList{project: project, role: "team_lead", team: team, input: agentactions.UIList{States: []agentactions.UIState{state}}}}
	}
	master := func(key string) agentactions.UIState {
		return agentactions.UIState{Key: key, Script: &pb.UiPageScript{Selector: "button"}}
	}
	page := agentactions.UIState{Key: "A", Script: &pb.UiPageScript{Instances: []*pb.UiInstance{{Key: "bar"}}}}
	masters := map[uiDependency]uiMaster{{"large", "bar"}: {team: "components"}}
	large := []*uiCandidate{list("large", "misc", master("button")), list("large", "one", page), list("large", "components", master("bar"))}
	small := list("small", "own", master("pill"))

	var turns int
	taken := map[string]int64{}
	fair := map[string]bool{}
	largeLast := false
	for range 16 {
		queue := append([]*uiCandidate{small}, large...)
		if !largeLast {
			queue = append(append([]*uiCandidate{}, large...), small)
		}
		got := chooseUIList(queue, masters, nil, func(project string) int64 { return taken[project] })
		taken[got.project]++
		if got == &small.uiList {
			turns++
		} else if got == &large[0].uiList {
			fair["large"] = true
		}
		largeLast = got != &small.uiList
	}
	if turns != 8 {
		t.Fatalf("The small project took %d of 16 turns, want 8.", turns)
	}
	if !fair["large"] {
		t.Fatal("The large project's ordinary team never took a turn.")
	}
	small.ready = false
	if got := chooseUIList(append([]*uiCandidate{small}, large...), masters, nil, at(0)); got != &large[2].uiList {
		t.Fatal("A project that waits did not give its turn away.")
	}
}

func TestUIQueueNestedProducers(t *testing.T) {
	masters := map[uiDependency]uiMaster{{"p", "panel"}: {team: "a"}, {"p", "button"}: {team: "b"}}
	state := func(key, dep string) agentactions.UIState {
		s := agentactions.UIState{Key: key, Script: &pb.UiPageScript{}}
		if dep != "" {
			s.Script.Instances = []*pb.UiInstance{{Key: dep}}
		}
		return s
	}
	batch := func(team string, states ...agentactions.UIState) *uiCandidate {
		return &uiCandidate{ready: true, uiList: uiList{project: "p", team: team, role: "team_lead", input: agentactions.UIList{States: states}}}
	}
	page, panel, button := state("screen", "panel"), state("panel", "button"), state("button", "")
	first := batch("b", button)
	if got := chooseUIList([]*uiCandidate{batch("c", page), batch("a", panel), first}, masters, nil, at(0)); got != &first.uiList {
		t.Fatal("a consumer overtook its producer")
	}
	masters[uiDependency{"p", "button"}] = uiMaster{team: "a"}
	all := batch("a", page, panel, button)
	got := chooseUIList([]*uiCandidate{all}, masters, nil, at(0))
	if got == nil || got.input.States[0].Key != "button" || got.input.States[1].Key != "panel" || got.boundary != 1 {
		t.Fatalf("wrong nested order or boundary: %+v", got)
	}
}
