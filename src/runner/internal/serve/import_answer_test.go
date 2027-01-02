package serve

import (
	"encoding/json"
	"fmt"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/repositoryimport"
	"google.golang.org/protobuf/proto"
)

func TestCheckImportAnswerWithoutCheckout(t *testing.T) {
	stream, _ := start(t)
	encode := func(value any) []byte {
		t.Helper()
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	c := repositoryimport.Candidate{CandidateSpec: repositoryimport.CandidateSpec{Project: "project", Outputs: []repositoryimport.ReviewOutput{{ID: "guide", Area: "guide"}}}, Commit: "tip", Files: map[string]string{".lgtm/studio.json": "object"}}
	c.Digest = fmt.Sprintf("%x", sha(encode(c)))
	review := repositoryimport.Review{Candidate: c, Assignments: []repositoryimport.ReviewRecord{{ID: "check", Area: "guide", Reviewer: "slot"}}}
	review.Digest = fmt.Sprintf("%x", sha(encode(review)))
	verdict := &link.SubmitImportReviewRequest{Assignment: "check", Commit: c.Commit, Candidate: c.Digest, Approved: proto.Bool(false), Findings: []*link.ImportReviewFinding{{Key: "syntax", Output: "guide", Detail: "Wrong command"}}}
	body, err := proto.Marshal(&link.ImportReviewSubmission{Commit: c.Commit, PreviousReview: encode(review), Answer: &link.ImportReviewAnswer{Assignment: "check", Reviewer: "worker", Verdict: verdict}})
	if err != nil {
		t.Fatal(err)
	}
	for n, project := range []string{"project", "other"} {
		id := callID(n + 1)
		op := &link.CheckImportAnswer{ProjectId: project, Size: uint64(len(body)), Sha256: sha(body)}
		stream.call(&link.MachineCall{CallId: id, Kind: &link.MachineCall_CheckImportAnswer{CheckImportAnswer: op}})
		stream.down <- &link.ServeResponse{Down: &link.ServeResponse_Bytes{Bytes: &link.CallBytes{CallId: id, Data: body}}}
		if credit := stream.next(t); credit.GetCredit().GetChunks() != 1 {
			t.Fatal(credit)
		}
		stream.down <- &link.ServeResponse{Down: &link.ServeResponse_End{End: &link.CallEnd{CallId: id}}}
		reply := stream.next(t).GetReply()
		if project != c.Project {
			if reply.GetError() == nil {
				t.Fatal("wrong project accepted", reply)
			}
			continue
		}
		if got := reply.GetCheckImportAnswer(); got.GetManifest() != c.Digest || got.Commit != c.Commit || got.Problem != "" {
			t.Fatal(reply)
		}
	}
}
