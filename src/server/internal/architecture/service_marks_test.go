package architecture

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The tests of this file cover the marks of packages as outside services. The parity work of
// 2026-12-19 follows Floorplan, whose author of the map picks the meaningful outside packages: the
// dedicated agent of a repository marks a package that its scan recorded with architecture_describe,
// and the server checks the mark and keeps it in that repository's own analysis. No name of a
// package makes it a service.

// packagesScan is realScan, whose website imports five packages: a text message library that the
// agent marks, two utility libraries, a library named like a well-known payment library that the
// agent leaves unmarked, and a library of maps whose marks the server refuses.
func packagesScan(revision string, ids ...string) *linkv1.ArchitectureScan {
	scan := realScan(revision)
	for _, id := range ids {
		scan.Externals = append(scan.Externals, &linkv1.ArchitectureScanExternal{
			Id: id, Kind: "package", Name: strings.TrimPrefix(id, "npm:"), UseCount: 1,
			Uses: []*linkv1.ArchitectureScanAccess{{Path: "web/src/api/client.ts", Line: 2}},
		})
	}
	return scan
}

// realFixtureOn turns a fixture into one that runs the graph package itself.
func realFixtureOn(f *fixture) *fixture {
	f.stop()
	f.real = true
	f.restart()
	return f
}

// usedCard finds the card of an outside item on the system view of a graph, or nil.
func usedCard(board *lgtmv1.ArchitectureBoard, id string) *lgtmv1.ArchitectureCard {
	for _, card := range board.GetUses() {
		if card.GetId() == id {
			return card
		}
	}
	return nil
}

func TestTheAgentMarksAScannedPackageAsAnOutsideServiceOfItsOwnRepository(t *testing.T) {
	t.Parallel()
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		agentMarksAScannedPackage(t, realFixtureOn(newFixture(t)))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		agentMarksAScannedPackage(t, realFixtureOn(newPostgresFixture(t)))
	})
}

func agentMarksAScannedPackage(t *testing.T, f *fixture) {
	// The other repository's scan records a package that the first repository's scan does not.
	f.hub.set(func(h *fakeHub) {
		h.next = packagesScan("2222222222222222222222222222222222222222", "npm:@acme/sms", "npm:@acme/ledger")
	})
	started, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureAnalysisRequest{
		RepositoryId: f.other, Checkout: f.checkout(f.otherFolder),
	}))
	if err != nil {
		t.Fatal(err)
	}
	other := f.ended(started.Msg.GetJob().GetId())
	if other.state != jobSucceeded {
		t.Fatalf("The other repository's analysis ended as %v: %s", other.state, other.failureSentence)
	}

	first := packagesScan("1111111111111111111111111111111111111111", "npm:@acme/sms", "npm:lodash", "npm:react", "npm:stripe", "npm:@acme/maps")
	// More packages than the system view has room for, each used more often than the marked one, so that only its mark
	// keeps the marked package among the outside cards.
	for i := range graph.MaxOutsideCards + 2 {
		use := &linkv1.ArchitectureScanAccess{Path: "web/src/api/client.ts", Line: uint32(20 + i)}
		first.Externals = append(first.Externals, &linkv1.ArchitectureScanExternal{
			Id: fmt.Sprintf("npm:util-%02d", i), Kind: "package", Name: fmt.Sprintf("util-%02d", i), UseCount: 3,
			Uses: []*linkv1.ArchitectureScanAccess{use, {Path: "web/src/main.tsx", Line: uint32(20 + i)}, {Path: "server/main.go", Line: uint32(20 + i)}},
		})
	}
	f.hub.set(func(h *fakeHub) { h.next = first })
	job := f.startJob(true, false)
	f.planning(job.GetId())
	if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(job.GetId()).describing() })

	// A package that the scan never recorded is refused, also one that another repository's scan
	// recorded. So are a name with a path, one with a secret and one with code.
	result := f.describe("agent-1",
		description("x:npm:@acme/sms", "Text messages", "Sends the order confirmation to the phone of the customer."),
		description("x:npm:@acme/ledger", "Ledger service", "Books every order into the accounts of the shop."),
		description("x:npm:never-scanned", "Payment provider", "Charges the card of the customer for each order."),
		description("x:npm:@acme/maps", "maps/v2 service", "Shows the shop on a map for the customer."),
		description("x:npm:@acme/maps", "Maps sk_"+"live_4eC39HqLyjWDarjtT1zdp7dc", "Shows the shop on a map for the customer."),
		description("x:npm:@acme/maps", "client.send() maps", "Shows the shop on a map for the customer."),
	).GetArchitecture().GetText()
	if !strings.Contains(result, "Saved 1 descriptions") {
		t.Fatalf("The batch did not save the one good mark: %q", result)
	}
	for _, want := range []string{
		"descriptions[2] (x:npm:@acme/ledger): names no file, route or package that the scan of this repository recorded",
		"descriptions[3] (x:npm:never-scanned): names no file, route or package that the scan of this repository recorded",
		"descriptions[4] (x:npm:@acme/maps): The name is a path.",
		"descriptions[5] (x:npm:@acme/maps): The text looks like a key",
		"descriptions[6] (x:npm:@acme/maps): The name holds code.",
	} {
		if !strings.Contains(result, want) {
			t.Fatalf("The answer misses %q: %q", want, result)
		}
	}

	// The mark lives in the first repository's analysis only.
	if rows := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1 AND item LIKE 'x:%'`, f.repo); rows != 1 {
		t.Fatalf("The first repository holds %d marks, want 1", rows)
	}
	if rows := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1`, f.other); rows != 0 {
		t.Fatalf("The other repository holds %d descriptions, want none", rows)
	}

	// The end of a job prunes the descriptions of items that no kept scan holds, and keeps the mark
	// of a package that the scan still records.
	scan := packagesScan("1111111111111111111111111111111111111111", "npm:@acme/sms")
	f.write(func(ctx context.Context, tx *store.Tx) error { return pruneDescriptions(ctx, tx, f.repo, scan) })
	if rows := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1 AND item = 'x:npm:@acme/sms'`, f.repo); rows != 1 {
		t.Fatal("The prune dropped the mark of a package that the scan still records.")
	}

	board, err := f.board(f.state(f.repo).GetGraph().GetId())
	if err != nil {
		t.Fatal(err)
	}
	// The marked package is an outside service with the agent's name and an arrow from the area that
	// imports it. No host is needed.
	sms := usedCard(board, "x:npm:@acme/sms")
	if sms == nil || !sms.GetService() || sms.GetLabel() != "Text messages" || sms.GetDetailKind() != "package" {
		t.Fatalf("The marked package is not an outside service: %v", board.GetUses())
	}
	arrow := false
	for _, link := range board.GetLinks() {
		arrow = arrow || link.GetTo() == sms.GetId() && link.GetFrom() == "a:storefront"
	}
	if !arrow {
		t.Fatalf("No arrow reaches the marked package from the website: %v", board.GetLinks())
	}
	// The utility libraries, the library named like a payment library and the refused library stay
	// packages.
	for _, id := range []string{"x:npm:lodash", "x:npm:react", "x:npm:stripe", "x:npm:@acme/maps"} {
		if card := usedCard(board, id); card != nil && card.GetService() {
			t.Fatalf("The unmarked package %s is an outside service: %v", id, card)
		}
	}
	// The other repository records the same package, and its map has no mark of it.
	otherBoard, err := f.board(other.graphID)
	if err != nil {
		t.Fatal(err)
	}
	if card := usedCard(otherBoard, "x:npm:@acme/sms"); card == nil || card.GetService() || card.GetLabel() == "Text messages" {
		t.Fatalf("The mark of one repository reached another: %v", otherBoard.GetUses())
	}
}
