package linktest

import (
	"os"
	"path/filepath"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestActionDispatchDescriptionCrossesTheRunnerLink(t *testing.T) {
	t.Parallel()
	f := newRestFFixture(t, false)
	const path = ".github/workflows/dispatch.yml"
	const workflow = `on:
  workflow_dispatch:
    inputs:
      label:
        description: The label of the completed run.
      flag:
        type: boolean
jobs:
  check:
    runs-on: self-hosted
    steps:
      - run: echo check
`
	if err := os.WriteFile(filepath.Join(f.checkout, path), []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range f.list(t, &webv1.ListActionsRequest{RepositoryId: f.repositoryID}) {
		if file.GetPath() != path {
			continue
		}
		fields := file.GetDispatchInputs()
		if len(fields) != 2 || fields[0].GetDescription() != "The label of the completed run." || fields[1].GetDescription() != "" {
			t.Fatalf("The server listed dispatch inputs %v, want the workflow description on the first input only.", fields)
		}
		return
	}
	t.Fatal("The server did not list the dispatch workflow.")
}
