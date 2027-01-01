package serve

import (
	"bytes"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"google.golang.org/protobuf/proto"
)

func TestImportPlanExchange(t *testing.T) {
	stream, root := startWithOptions(t, Options{ImportStateDir: t.TempDir(), RunnerID: "runner"})
	architectureCheckout(t, root)
	commit := strings.TrimSpace(architectureGit(t, root, "rev-parse", "HEAD"))
	const source = "web/app.ts#things"
	inventory := &link.ImportInventory{Items: []*link.ImportItem{
		{Key: "page", Observations: []*link.ImportObservation{{Path: "0/0", Source: source, Shape: "blue", Tag: "button"}}},
		{Key: "component", Component: true, Source: source},
	}}
	send := func(n int, change func(*link.ImportOperation), success bool) []byte {
		t.Helper()
		id := callID(n)
		data, err := proto.Marshal(inventory)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		op := &link.ImportOperation{Version: 1, RunnerId: "runner", CheckoutGeneration: 1, AttemptId: "attempt", ExpiresUnixMs: time.Now().Add(time.Minute).UnixMilli(), ProjectId: "project", OperationId: "compose", AssignmentId: "assignment", LeaseGeneration: 1, ScopeRevision: "revision", SourceCommit: commit, InventorySize: uint64(len(data)), InventorySha256: sum[:]}
		if change != nil {
			change(op)
		}
		stream.call(&link.MachineCall{CallId: id, CheckoutPath: root, Kind: &link.MachineCall_PlanImport{PlanImport: op}})
		stream.down <- &link.ServeResponse{Down: &link.ServeResponse_Bytes{Bytes: &link.CallBytes{CallId: id, Data: data}}}
		stream.down <- &link.ServeResponse{Down: &link.ServeResponse_End{End: &link.CallEnd{CallId: id}}}
		frame := stream.next(t)
		for frame.GetCredit() != nil {
			frame = stream.next(t)
		}
		rep := frame.GetReply()
		if rep.GetCallId() != id {
			t.Fatal(frame)
		}
		if !success {
			if rep.GetError() == nil {
				t.Fatal(rep)
			}
			return nil
		}
		receipt := rep.GetPlanImport()
		if !proto.Equal(receipt.GetOperation(), op) {
			t.Fatal(rep)
		}
		var raw []byte
		for {
			f := stream.next(t)
			if part := f.GetBytes(); part != nil {
				if part.CallId != id || part.Offset != uint64(len(raw)) {
					t.Fatal(f)
				}
				raw = append(raw, part.Data...)
				continue
			}
			if f.GetEnd().GetCallId() != id || f.GetEnd().GetError() != nil {
				t.Fatal(f)
			}
			break
		}
		digest := sha256.Sum256(raw)
		var plan link.ImportPlan
		if uint64(len(raw)) != receipt.PlanSize || !bytes.Equal(receipt.PlanSha256, digest[:]) || proto.Unmarshal(raw, &plan) != nil || len(plan.Tasks) != 2 || len(plan.Tasks[1].Bindings) != 1 || plan.Tasks[1].Bindings[0].Key != "component" {
			t.Fatal(receipt, &plan)
		}
		return raw
	}
	first := send(1, nil, true)
	for i, f := range []func(*link.ImportOperation){
		func(o *link.ImportOperation) { o.Version++ },
		func(o *link.ImportOperation) { o.AssignmentId = "" },
		func(o *link.ImportOperation) { o.InventorySize++ },
		func(o *link.ImportOperation) { o.InventorySize = 1 << 40 },
		func(o *link.ImportOperation) { o.InventorySha256[0]++ },
		func(o *link.ImportOperation) { o.SourceCommit = strings.Repeat("a", 40) },
	} {
		send(i+2, f, false)
	}
	inventory.Items[1].Source = "missing.ts#things"
	send(8, nil, false)
	inventory.Items[1].Source = "web/app.ts#thing"
	send(9, nil, false)
	inventory.Items[1].Source = source
	if !bytes.Equal(first, send(10, nil, true)) {
		t.Fatal("the intervening refusals changed the answer")
	}
}

// The managed preview is served entirely through the fake stream. Only the
// component roots are selected. There are no placement selectors.
func TestPlannedCaptureBrowser(t *testing.T) {
	if os.Getenv("LGTM_UI_BROWSER_TEST") != "1" {
		t.Skip("requires the Chromium browser sandbox")
	}
	deps, err := filepath.Abs("../../../../node_modules")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("LGTM_UI_NODE_MODULES", deps)
	fake := &fakePreviews{response: []byte(`<!doctype html><aside data-lgtm-source="web/app.ts#Panel"><button data-lgtm-source="web/app.ts#Button@primary"><svg width="16" height="16" data-lgtm-source="web/app.ts#Icon"><path d="M1 1H9V9Z"/></svg></button></aside>`)}
	preview := uiExchange{fake}
	capture := func(s *link.UiPageScript) []byte {
		t.Helper()
		_, reader, failure := preview.Exchange(t.Context(), &link.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-000000000001", Capture: s, ComponentCapture: s.Selector != ""}, nil)
		if failure != nil {
			t.Fatal(failure)
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	inv := &link.ImportInventory{}
	selectors := map[string]string{"screen": "", "panel": "aside", "button": "button", "icon": "svg"}
	for key, selector := range selectors {
		data := capture(&link.UiPageScript{Route: "/", Selector: selector, Observe: true})
		rows, err := repositoryimport.Observations(data)
		if err != nil {
			t.Fatal(err)
		}
		item := &link.ImportItem{Key: key, Observations: rows}
		if selector != "" {
			item.Component = true
			item.Source = rows[0].Source
		}
		inv.Items = append(inv.Items, item)
	}
	plan, err := repositoryimport.Plan(inv)
	if err != nil || len(plan.GetQuestions()) != 0 || len(plan.Tasks) != 4 {
		t.Fatalf("%v %v", plan, err)
	}
	keys := []string{"icon", "button", "panel", "screen"}
	for i, task := range plan.Tasks {
		if task.Blocked || task.Key != keys[i] || len(task.Bindings) != i {
			t.Fatal(plan)
		}
		data := capture(&link.UiPageScript{Route: "/", Selector: selectors[task.Key], Instances: task.Bindings})
		if i > 0 && (!bytes.Contains(data, []byte(`"t":"instance"`)) || !bytes.Contains(data, []byte(`"of":"`+keys[i-1]+`"`))) {
			t.Fatalf("%s omitted its dependency", task.Key)
		}
	}
}
