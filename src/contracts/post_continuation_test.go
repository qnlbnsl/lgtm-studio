package contracts_test

import (
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

func TestOwnerPostContinuationDescriptionAndOlderWebsite(t *testing.T) {
	t.Parallel()
	matchDescription(t, "testdata/golden/work.txt")
	// Model an older website's descriptor with only the original eight fields.
	file := protodesc.ToFileDescriptorProto(v1.File_lgtm_v1_work_proto)
	for _, message := range file.MessageType {
		if message.GetName() == "CreatePostRequest" {
			message.Field = message.Field[:8]
		}
	}
	olderFile, err := protodesc.NewFile(file, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	older := dynamicpb.NewMessage(olderFile.Messages().ByName("CreatePostRequest"))
	legacyJSON := []byte(`{"projectId":"project","toAgentIds":["agent"],"kind":"POST_KIND_QUESTION","text":"What is the status?","needsReply":true}`)
	if err := protojson.Unmarshal(legacyJSON, older); err != nil {
		t.Fatal(err)
	}
	wire, err := proto.Marshal(older)
	if err != nil {
		t.Fatal(err)
	}
	var current v1.CreatePostRequest
	if err := proto.Unmarshal(wire, &current); err != nil {
		t.Fatal(err)
	}
	if current.ProjectId != "project" || !current.NeedsReply || len(current.Continuations) != 0 {
		t.Fatalf("The older request must decode with no continuation: %v", &current)
	}
	if err := protojson.Unmarshal(legacyJSON, &current); err != nil {
		t.Fatal(err)
	}
	// An older binary peer must preserve the added binding as an unknown field.
	current.Continuations = []*v1.ModelContinuationBinding{{RecipientAgentId: "agent", AssignmentId: "assignment", AssignmentResolutionId: "resolution", ClassificationRevision: 1, ActiveLaunchId: "start"}}
	wire, err = proto.Marshal(&current)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Unmarshal(wire, older); err != nil {
		t.Fatal(err)
	}
	wire, err = proto.Marshal(older)
	if err != nil {
		t.Fatal(err)
	}
	var returned v1.CreatePostRequest
	if err := proto.Unmarshal(wire, &returned); err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(&current, &returned) {
		t.Fatal("An older binary peer discarded the continuation binding.")
	}
}
