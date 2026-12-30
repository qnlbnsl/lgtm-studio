package contracts_test

import (
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestOwnerPostWithoutContinuation(t *testing.T) {
	t.Parallel()
	matchDescription(t, "testdata/golden/work.txt")
	request := []byte(`{"projectId":"project","toAgentIds":["agent"],"kind":"POST_KIND_QUESTION","text":"What is the status?","needsReply":true}`)
	var current v1.CreatePostRequest
	if err := protojson.Unmarshal(request, &current); err != nil {
		t.Fatal(err)
	}
	if current.ProjectId != "project" || !current.NeedsReply || len(current.Continuations) != 0 {
		t.Fatalf("A request without a continuation decoded as %v", &current)
	}
}
