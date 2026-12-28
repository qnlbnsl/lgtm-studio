package actions

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestPublicFileListsDispatchInputs(t *testing.T) {
	t.Parallel()
	inputs := []*linkv1.DispatchInput{
		{Name: "channel", Description: "The release channel.", Type: "choice", Required: true, Options: []string{"preview", "stable"}},
		{Name: "dry_run", Type: "boolean", DefaultValue: structpb.NewBoolValue(false)},
	}
	want := &lgtmv1.ActionFile{DispatchInputs: []*lgtmv1.DispatchInput{
		{Name: "channel", Description: "The release channel.", Type: "choice", Required: true, Options: []string{"preview", "stable"}},
		{Name: "dry_run", Type: "boolean", DefaultValue: structpb.NewBoolValue(false)},
	}}
	if got := publicFile(&linkv1.ActionFile{DispatchInputs: inputs}); !proto.Equal(got, want) {
		t.Errorf("The website listing is %v, want %v.", got, want)
	}
}
