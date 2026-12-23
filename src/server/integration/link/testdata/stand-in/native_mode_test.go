package main

import (
	"reflect"
	"testing"
)

// TestNativeModeCalls checks that each call of a prompt takes one whole JSON object as its
// arguments, also when a string of the arguments holds a brace and a semicolon (finding 7 of the
// review of x6).
func TestNativeModeCalls(t *testing.T) {
	t.Parallel()
	type call struct {
		Tool      string
		Arguments map[string]any
	}
	for _, c := range []struct {
		text string
		want []call
	}{
		{`call start_worker {"task":"a"}; call start_worker {"task":"b"}`,
			[]call{{"start_worker", map[string]any{"task": "a"}}, {"start_worker", map[string]any{"task": "b"}}}},
		{`call start_worker {"task":"run {x}; then y"}`, []call{{"start_worker", map[string]any{"task": "run {x}; then y"}}}},
		{`call list_workers {} `, []call{{"list_workers", map[string]any{}}}},
		{`call list_workers {"a":1} and more`, []call{{"list_workers", nil}}},
		{`call start_worker {"task":"call list_workers now"} and more`, []call{{"start_worker", nil}}},
		{`no call here`, nil},
	} {
		var got []call
		for _, found := range nativeModeCalls(c.text) {
			got = append(got, call{found.tool, found.arguments})
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("The calls of %q are %+v, want %+v.", c.text, got, c.want)
		}
	}
}
