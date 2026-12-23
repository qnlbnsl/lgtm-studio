package agents

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// A kept agent's start keeps its first turn unfinished in the client, so the keeper link decides
// whether its checkout is busy. An idle kept agent leaves a Git pull free to run.
func TestCheckoutBusyReadsTheKeeperTurn(t *testing.T) {
	t.Parallel()
	const path = "/checkouts/lead"
	l := newLead("agent", "start", "run")
	l.checkout = &folders.Reserved{Path: path}
	l.turn = newRunnerTurn(1)
	link := &keeperLink{}
	l.keeper = link
	r := &Runner{leads: map[string]*lead{l.id: l}}
	var g Generator
	g.Keep(r)

	if g.CheckoutBusy(path) {
		t.Fatal("An idle kept agent made its checkout busy.")
	}
	link.turnOpen = true
	if !g.CheckoutBusy(path) {
		t.Fatal("A kept agent with an open turn left its checkout free.")
	}
	l.keeper = nil
	link.turnOpen = false
	if !g.CheckoutBusy(path) {
		t.Fatal("An unfinished turn of an agent in this process left its checkout free.")
	}
}
