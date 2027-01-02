package agents

import (
	"strings"
	"testing"
)

func TestImportReviewTool(t *testing.T) {
	const args = `{"assignment":"scope","commit":"head","candidate":"digest","approved":false,"findings":[{"output":"guide","key":"missing","detail":"Check this."}],"notes":["Baseline."]}`
	req, refusal := toolRequest("submit_import_review", []byte(args))
	v := req.GetSubmitImportReview()
	if refusal != "" || v.GetAssignment() != "scope" || v.Approved == nil || v.GetApproved() || len(v.Findings) != 1 || v.Findings[0].Detail != "Check this." {
		t.Fatal(v, refusal)
	}
	for _, bad := range []string{strings.Replace(args, "false", `"false"`, 1), strings.Replace(args, "detail", "wrong", 1)} {
		if _, reason := toolRequest("submit_import_review", []byte(bad)); reason == "" {
			t.Fatal("accepted", bad)
		}
	}
}
