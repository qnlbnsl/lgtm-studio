package actions

import (
	"encoding/json"
	"reflect"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
)

func TestParseListsDispatchInputsInWorkflowOrder(t *testing.T) {
	t.Parallel()
	workflow := []byte(`on:
  push:
  workflow_dispatch:
    inputs:
      channel:
        type: choice
        options: [preview, stable]
        default: preview
      count:
        type: number
        default: 0
      dry_run:
        type: boolean
        default: false
      version:
        required: true
      target:
        type: environment
        default: preview
      note:
        type: string
        default: ""
jobs:
  check:
    steps:
      - run: echo check
`)
	file := Parse(".github/workflows/check.yml", workflow).File
	data, err := protojson.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	var listing struct {
		DispatchInputs []map[string]any
	}
	if err := json.Unmarshal(data, &listing); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{
		{"name": "channel", "type": "choice", "options": []any{"preview", "stable"}, "defaultValue": "preview"},
		{"name": "count", "type": "number", "defaultValue": float64(0)},
		{"name": "dry_run", "type": "boolean", "defaultValue": false},
		{"name": "version", "type": "string", "required": true},
		{"name": "target", "type": "environment", "defaultValue": "preview"},
		{"name": "note", "type": "string", "defaultValue": ""},
	}
	if !reflect.DeepEqual(listing.DispatchInputs, want) {
		t.Errorf("The action lists %#v, want %#v.", listing.DispatchInputs, want)
	}
}
