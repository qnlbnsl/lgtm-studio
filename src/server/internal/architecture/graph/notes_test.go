package graph

import (
	"slices"
	"strings"
	"testing"
)

// TestEachChangedCardCarriesItsOwnNote checks that the cards that changed through a task need a
// note, that the agent reads the evidence of each, that an accepted note appears on its own card
// and on its change only, that a card without a note shows none, and that a note of another task
// does not apply.
func TestEachChangedCardCarriesItsOwnNote(t *testing.T) {
	t.Parallel()
	since := strings.Repeat("e", 40)
	g := recentWorkGraph(t, since, nil)
	done, required := g.ChangeNoteProgress()
	// The changed store and the new worker file of the newer task, and nothing else: the read-me
	// was deleted, and the other changes have no task.
	if done != 0 || required != 2 {
		t.Fatalf("progress = %d of %d, want 0 of 2", done, required)
	}
	pending, total := g.PendingChangeNotes(10)
	if total != 2 || len(pending) != 2 {
		t.Fatalf("pending = %v (%d)", pending, total)
	}
	var store PendingNote
	for _, p := range pending {
		if p.Path == "server/orders/store.go" {
			store = p
		}
	}
	if store.Task != "1.2 Retry shipping" || store.Done != "The worker retries." || store.Change != "changed" ||
		!slices.Equal(store.Commits, []string{workC2[:12]}) || !slices.Equal(store.Touched, []string{"worker/retry.go"}) {
		t.Errorf("the evidence of the store = %+v", store)
	}
	if _, why := g.ChangeNoteTarget("web/src/new.tsx"); why == "" {
		t.Error("a card that changed through no task takes a note")
	}
	if _, why := g.ChangeNoteTarget("server/orders/handler.go"); why == "" {
		t.Error("a card that did not change takes a note")
	}

	storeID, _ := g.Resolve("server/orders/store.go")
	workerID, _ := g.Resolve("worker/retry.go")
	notes := []ChangeNote{
		{Item: storeID, TaskID: "task-newer", Note: "Now records every shipping attempt, so that a failed shipment can be tried again."},
		{Item: workerID, TaskID: "task-older", Note: "A note of a task through which this card did not change."},
	}
	g = recentWorkGraph(t, since, notes)
	if done, required := g.ChangeNoteProgress(); done != 1 || required != 2 {
		t.Errorf("progress with one note = %d of %d, want 1 of 2", done, required)
	}
	b, err := g.Board("a:server.orders", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for _, c := range b.GetCards() {
		switch {
		case c.GetId() == storeID:
			seen = true
			if c.GetChangeNote() != notes[0].Note || c.GetChangeTaskId() != "task-newer" {
				t.Errorf("the store card = %q of %q", c.GetChangeNote(), c.GetChangeTaskId())
			}
		case c.GetChangeNote() != "":
			t.Errorf("card %s carries the note %q", c.GetId(), c.GetChangeNote())
		}
	}
	if !seen {
		t.Fatalf("the board of the server holds no store card: %v", b.GetCards())
	}
	top, _ := g.Board("", 0, nil, nil)
	for _, c := range top.GetCards() {
		if c.GetChangeNote() != "" {
			t.Errorf("area %s carries the note %q", c.GetId(), c.GetChangeNote())
		}
	}
	for _, c := range g.Summary().GetRecentChanges() {
		want := ""
		if c.GetPath() == "server/orders/store.go" {
			want = notes[0].Note
		}
		if c.GetNote() != want {
			t.Errorf("the change of %s has the note %q, want %q", c.GetPath(), c.GetNote(), want)
		}
	}
	if got := g.ChangeNotes(); len(got) != 1 || got[storeID] != notes[0].Note {
		t.Errorf("applied notes = %v", got)
	}
}

// TestCheckChangeNote checks what the server refuses in a note: an empty, short or long note, more
// than two sentences, a copy of the task's words, a path outside the card, a secret and source.
func TestCheckChangeNote(t *testing.T) {
	t.Parallel()
	g := recentWorkGraph(t, strings.Repeat("e", 40), nil)
	target, why := g.ChangeNoteTarget("server/orders/store.go")
	if why != "" {
		t.Fatalf("the changed store takes no note: %s", why)
	}
	good := "Now records every shipping attempt, so that a failed shipment can be tried again."
	if reason := CheckChangeNote(target, good); reason != "" {
		t.Fatalf("a good note is refused: %s", reason)
	}
	for _, accepted := range []string{
		"Now records every attempt in store.go, so that the worker knows what to retry.",
		"Keeps each attempt and its reason. The worker reads them to decide on the next try.",
		"Records attempts for read/write access by the worker that retries shipments.",
	} {
		if reason := CheckChangeNote(target, accepted); reason != "" {
			t.Errorf("%q is refused: %s", accepted, reason)
		}
	}
	for name, note := range map[string]string{
		"empty":             "  ",
		"short":             "Records attempts.",
		"long":              strings.Repeat("Records every shipping attempt again. ", 9),
		"three sentences":   "Records attempts. Keeps reasons. Tells the worker.",
		"the summary":       "The worker retries.",
		"the whole summary": "The worker retries failed shipments three times and records each attempt in the order store.",
		"inside the goal":   "Make the shop recover from failed shipments without anyone stepping in.",
		"holds the goal":    "Changed so as to make the shop recover from failed shipments without anyone stepping in.",
		"the title":         "Retry shipping",
		"another file":      "Now records attempts that worker/retry.go reads to try a shipment again.",
		"another name":      "Now records attempts that retry.go reads to try a shipment again.",
		"a folder":          "Now records attempts for everything under server/orders/ and its neighbours.",
		"an address":        "Now records attempts that https://example.org/hook receives after each try.",
		"a token":           "Now records attempts and signs them with ghp_abcdefghijklmnopqrstuvwxyz0123456789 for the worker.",
		"a password":        "Now records attempts with password=hunter22 so that the worker can sign in.",
		"a key":             "Now holds -----BEGIN RSA PRIVATE KEY----- for signing every recorded attempt.",
		"a call":            "Now calls saveAttempt(order) after each failed shipment is reported.",
		"a statement":       "Now runs if (failed) { retry() } after each failed shipment.",
		"an arrow":          "Now maps attempts => retries for every failed shipment of an order.",
	} {
		if CheckChangeNote(target, note) == "" {
			t.Errorf("the note with %s is accepted: %q", name, note)
		}
	}
}
