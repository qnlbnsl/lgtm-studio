package architecture

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestARefreshReusesDescriptionsAcrossCommitsAndRunners follows two cases that Floorplan does not
// have, because its map belongs to one clone: a checkout that moves back to an older commit gets the
// descriptions of that commit again, and a second client of the same repository reuses the
// descriptions that the first runner's analysis wrote.
func TestARefreshReusesDescriptionsAcrossCommitsAndRunners(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	refund := func(version string) *linkv1.ArchitectureScanFile {
		return &linkv1.ArchitectureScanFile{Path: "server/orders/refund.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: 10, Bytes: 200, Hash: "body-" + version, Signature: "offers-" + version}
	}
	const one, two = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	f.hub.set(func(h *fakeHub) { h.next = realScan(one, refund("1")) })
	f.succeed(false)
	// The descriptions that the agent wrote at the two commits. Each version of the file keeps its own.
	f.write(func(ctx context.Context, tx *store.Tx) error {
		for _, d := range [][3]string{{"1", "Refunds", "Pays the money back."}, {"2", "Refunds and credits", "Pays the money back or gives a credit."}} {
			if _, err := tx.Exec(ctx, `INSERT INTO architecture_descriptions (repository_id, item, fingerprint, signature, label, summary, job_id, updated_at)
				VALUES ($1, 'f:server/orders/refund.go', $2, $3, $4, $5, 'job-earlier', $6)`, f.repo, "body-"+d[0], "offers-"+d[0], d[1], d[2], time.Now()); err != nil {
				return err
			}
		}
		return nil
	})
	label := func(graphID string) (string, string) {
		item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: graphID, ItemId: "server/orders/refund.go"}))
		if err != nil {
			t.Fatal(err)
		}
		return item.Msg.GetItem().GetCard().GetLabel(), item.Msg.GetItem().GetDescribedBy()
	}

	// The checkout moves to the second commit, and then back to the first.
	f.hub.set(func(h *fakeHub) { h.next = realScan(two, refund("2")) })
	if name, by := label(f.succeed(true).graphID); name != "Refunds and credits" || by != "agent" {
		t.Fatalf("The second commit is drawn with %q by %q", name, by)
	}
	f.hub.set(func(h *fakeHub) { h.next = realScan(one, refund("1")) })
	back := f.succeed(true)
	if name, by := label(back.graphID); name != "Refunds" || by != "agent" {
		t.Fatalf("After the rollback the file is drawn with %q by %q, want the description of the first commit", name, by)
	}

	// A second client of the same repository refreshes the same commit and reuses the descriptions.
	laptopFolder := newID(t)
	f.write(func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path) VALUES ($1, $2, $3, '/work/shop')`,
			laptopFolder, f.repo, f.otherMachine)
		return err
	})
	rows := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1`, f.repo)
	request := f.startRequest(false, true)
	request.Checkout = f.checkout(laptopFolder)
	started, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(request))
	if err != nil {
		t.Fatal(err)
	}
	other := f.ended(started.Msg.GetJob().GetId())
	if other.state != jobSucceeded || other.machineID != f.otherMachine {
		t.Fatalf("The refresh did not run on the second client: %v %s", other.state, other.machineID)
	}
	if name, by := label(other.graphID); name != "Refunds" || by != "agent" {
		t.Fatalf("The second client drew the file with %q by %q", name, by)
	}
	if info := f.state(f.repo).GetGraph(); info.GetRunnerName() != "laptop" || info.GetId() != other.graphID {
		t.Fatalf("The newest graph is not the one of the second client: %v", info)
	}
	// Nothing was described again.
	if after := f.count(`SELECT count(*) FROM architecture_descriptions WHERE repository_id = $1`, f.repo); after != rows {
		t.Fatalf("The refresh on the second client wrote descriptions again: %d rows, then %d", rows, after)
	}
}
