package api

import (
	"fmt"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestArchitectureBoardReadLimit(t *testing.T) {
	t.Parallel()
	req := &web.GetArchitectureBoardRequest{GraphId: "saved"}
	for i := range 256 {
		// Control characters can take six bytes each in a JSON string.
		req.ComponentPaths = append(req.ComponentPaths, fmt.Sprintf("%03d/", i)+strings.Repeat("\x01", 1020))
	}
	for i := range 48 {
		req.ItemIds = append(req.ItemIds, fmt.Sprintf("f:%02d", i)+strings.Repeat("\x01", 1020))
	}
	body, err := protojson.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	limit := webReadMaxBytes(rpc.ArchitectureServiceGetArchitectureBoardProcedure)
	if proto.Size(req) > limit || len(body) > limit || limit > 2<<20 {
		t.Fatalf("board size in binary %d, JSON %d, limit %d", proto.Size(req), len(body), limit)
	}
	if webReadMaxBytes(rpc.ArchitectureServiceGetArchitectureItemProcedure) != protectedReadMaxBytes {
		t.Fatal("other graph reads must retain the default bound")
	}
}
