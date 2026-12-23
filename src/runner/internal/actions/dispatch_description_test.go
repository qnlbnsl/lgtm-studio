package actions

import "testing"

func TestParseReadsDispatchDescriptions(t *testing.T) {
	t.Parallel()
	workflow := []byte(`on:
  workflow_dispatch:
    inputs:
      label:
        description: >-
          A label for the
          completed run.
      flag:
        type: boolean
jobs:
  check:
    steps:
      - run: echo check
`)
	fields := Parse(".github/workflows/check.yml", workflow).File.GetDispatchInputs()
	if len(fields) != 2 {
		t.Fatalf("The workflow has %d inputs, want 2.", len(fields))
	}
	if got := fields[0].GetDescription(); got != "A label for the completed run." {
		t.Errorf("The first description is %q, want the folded workflow description.", got)
	}
	if got := fields[1].GetDescription(); got != "" {
		t.Errorf("The flag has description %q, want none.", got)
	}
}
