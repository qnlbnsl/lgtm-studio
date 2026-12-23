package serve

import (
	"bytes"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestActionListingScreensDispatchDescriptions(t *testing.T) {
	t.Parallel()
	server := New(Options{Screen: func(text []byte) ([]byte, error) {
		return bytes.ReplaceAll(text, []byte("SECRET"), []byte("***")), nil
	}})
	input := &linkv1.DispatchInput{Name: "label", Description: "Use SECRET as the label."}
	listed := &linkv1.ListActionsReply{Actions: []*linkv1.ActionFile{{DispatchInputs: []*linkv1.DispatchInput{input}}}}
	if err := server.screenActions(listed); err != nil {
		t.Fatal(err)
	}
	if got := input.GetDescription(); got != "Use *** as the label." {
		t.Errorf("The screened description is %q, want the masked text.", got)
	}
}
