package serve

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestImportRefreshExchange(t *testing.T) {
	stream, root := startWithOptions(t, Options{})
	architectureCheckout(t, root)
	revision := strings.TrimSpace(architectureGit(t, root, "rev-parse", "HEAD"))
	branch := strings.TrimSpace(architectureGit(t, root, "symbolic-ref", "--short", "HEAD"))
	req := &link.ImportRefresh{
		Request:      &link.ArchitectureProbe{ImportSince: strings.Repeat("f", 40)},
		Comparison:   &link.ArchitectureProbeReply{Revision: revision, Branch: branch, ImportCompared: true, ImportCommits: []*link.ArchitectureScanCommit{{Paths: []string{"web/app.ts", "api/server.go"}}}},
		CoveredPaths: []string{"api/server.go"}, Selection: &web.ImportExtras{Cells: []*web.ImportExtraChoice{
			{Component: "web", Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_NOW},
			{Component: "api", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_SKIP},
		}},
	}
	for i := 1; i <= 3; i++ {
		if i == 3 {
			req.Comparison.Revision = strings.Repeat("c", 40)
		}
		data, err := proto.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256(data)
		if i == 2 {
			hash[0]++
		}
		h := &link.ArchitectureProbe{ImportSince: req.Request.ImportSince, Revision: req.Comparison.Revision, RefreshSize: uint64(len(data)), RefreshSha256: hash[:]}
		call := &link.ArchitectureCall{Action: &link.ArchitectureCall_Probe{Probe: h}}
		id := callID(i)
		stream.call(&link.MachineCall{CallId: id, CheckoutPath: root, Kind: &link.MachineCall_Architecture{Architecture: call}})
		stream.down <- &link.ServeResponse{Down: &link.ServeResponse_Bytes{Bytes: &link.CallBytes{CallId: id, Data: data}}}
		stream.down <- &link.ServeResponse{Down: &link.ServeResponse_End{End: &link.CallEnd{CallId: id}}}
		reply := stream.next(t)
		for reply.GetCredit() != nil {
			reply = stream.next(t)
		}
		if i != 1 {
			if reply.GetReply().GetError() == nil {
				t.Fatal("stale refresh accepted", reply)
			}
			continue
		}
		receipt := reply.GetReply().GetArchitecture().GetProbe()
		body := stream.next(t).GetBytes().GetData()
		digest := sha256.Sum256(body)
		var result link.ImportRemainder
		if !bytes.Equal(receipt.GetRefreshSha256(), digest[:]) || proto.Unmarshal(body, &result) != nil || result.Revision != revision || !result.Architecture || len(result.Cells) != 1 || result.Cells[0].Component != "web" || stream.next(t).GetEnd().GetCallId() != id {
			t.Fatal(receipt, &result)
		}
	}
}
