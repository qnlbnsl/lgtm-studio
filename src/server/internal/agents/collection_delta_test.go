package agents

import (
	"slices"
	"strings"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestAgentDeltaClearsFieldsAndDoesNotResendTask(t *testing.T) {
	prev := &web.Agent{Id: "a", Task: proto.String(strings.Repeat("x", 15000)), Name: "A", ModelId: proto.String("model"), Paused: true, Context: &web.ContextUse{UsedTokens: 1000}}
	next := proto.Clone(prev).(*web.Agent)
	next.Paused = false
	next.ModelId = nil
	next.Context = nil
	next.Name = "B"
	delta, fields := agentDelta(prev, next)
	slices.Sort(fields)
	if !slices.Equal(fields, []string{"context", "modelId", "name", "paused"}) || delta.Id != "a" || delta.Task != nil || delta.Name != "B" || proto.Size(delta) > 64 {
		t.Fatal(fields, proto.Size(delta))
	}
	delta, fields = agentDelta(nil, next)
	if !proto.Equal(delta, next) || len(fields) > 0 {
		t.Fatal("new row needs a full baseline")
	}
	if _, fields = agentDelta(next, next); len(fields) != 1 || fields[0] != "id" {
		t.Fatal("unchanged feed position needs an identity-only frame")
	}
}
