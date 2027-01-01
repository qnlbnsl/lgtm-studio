package machinecalls

import (
	"bytes"
	"crypto/sha256"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportPlanRelay(t *testing.T) {
	for _, name := range []string{"accepted", "reassigned", "substituted", "truncated"} {
		t.Run(name, func(t *testing.T) {
			hub := NewHub(Limits{})
			stream, _, cancel := serveStream(t, hub, "runner")
			defer cancel()
			inventory := []byte("opaque inventory")
			hash := sha256.Sum256(inventory)
			op := &link.ImportOperation{Version: 1, RunnerId: "runner", CheckoutGeneration: 1, AttemptId: "attempt", ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli(), ProjectId: "project", OperationId: "compose", AssignmentId: "owner", LeaseGeneration: 2, ScopeRevision: "selection", SourceCommit: "source", InventorySize: uint64(len(inventory)), InventorySha256: hash[:]}
			req := Request{Call: &link.MachineCall{Kind: &link.MachineCall_PlanImport{PlanImport: op}}, Upload: inventory}
			out := startCall(hub, t.Context(), "runner", req)
			id := stream.next(t).GetCall().GetCallId()
			if id == "" || !bytes.Equal(stream.next(t).GetBytes().GetData(), inventory) || stream.next(t).GetEnd().GetCallId() != id {
				t.Fatal("missing upload")
			}
			data := []byte("opaque plan")
			sum := sha256.Sum256(data)
			receipt := &link.ImportReceipt{Operation: proto.CloneOf(op), PlanSize: uint64(len(data)), PlanSha256: sum[:]}
			switch name {
			case "reassigned":
				receipt.Operation.LeaseGeneration++
			case "substituted":
				data[0]++
			case "truncated":
				data = data[:4]
			}
			stream.send(&link.ServeRequest{Up: &link.ServeRequest_Reply{Reply: &link.CallReply{CallId: id, Result: &link.CallReply_PlanImport{PlanImport: receipt}}}})
			stream.send(&link.ServeRequest{Up: &link.ServeRequest_Bytes{Bytes: &link.CallBytes{CallId: id, Data: data}}})
			stream.send(&link.ServeRequest{Up: &link.ServeRequest_End{End: &link.CallEnd{CallId: id}}})
			got := waitCall(t, out)
			if name == "accepted" {
				if got.err != nil || !bytes.Equal(got.result.Data, data) {
					t.Fatal(got.err, got.result)
				}
			} else if got.err == nil || len(got.result.Data) > 0 {
				t.Fatalf("accepted %s plan", name)
			}
		})
	}
}
