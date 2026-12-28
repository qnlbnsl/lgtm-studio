package main

import (
	"strings"
	"testing"
)

func TestReadJoinTokenTrimsCarriageReturnAtEndOfInput(t *testing.T) {
	t.Parallel()
	const token = "fixture only, not a valid join token"
	for _, tc := range []struct {
		name, ending string
		full         bool
	}{
		{name: "carriage return at end of input", ending: "\r"},
		{name: "carriage return and line feed", ending: "\r\n"},
		{name: "no line ending"},
		{name: "full buffer and carriage return", ending: "\r", full: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := token
			if tc.full {
				want += strings.Repeat("x", 4096-len(want))
			}
			if readJoinToken(strings.NewReader(want+tc.ending)) != want {
				t.Error("The join token reader did not return the token without its line ending.")
			}
		})
	}
}
