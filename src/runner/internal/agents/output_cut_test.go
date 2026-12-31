package agents

import (
	"strings"
	"testing"
)

// TestACutCharacterWaitsForItsRest screens text whose reads end inside a character, as a harness
// writes it. Every step that returns text consumes bytes, so the sender ends, and the text arrives
// whole.
func TestACutCharacterWaitsForItsRest(t *testing.T) {
	t.Parallel()
	const want = "abc `'' ? \u2026 \u00e9\u00e8 \U0001f600 end"
	for name, filter := range map[string]OutputFilter{
		"keeper": (&keeperFilter{}).outputFilter(), "none": {},
		"secret": {NewText: func() TextStream { return &outputMaskStream{} }},
	} {
		for at := 1; at < len(want); at++ {
			for _, limit := range []int{5, maxOutputPiece} {
				s := &outputSender{opts: OutputOptions{Filter: filter}}
				if filter.NewText != nil {
					s.stream = filter.NewText()
				}
				var got strings.Builder
				var raw []byte
				spill := ""
				read := func(more string, final bool) {
					raw = append(raw, more...)
					for range 100 {
						text, consumed, rest, err := s.screenText(raw, spill, final, limit)
						if err != nil {
							t.Fatal(err)
						}
						if text == "" {
							return
						}
						if consumed == 0 && len(rest) >= len(spill) {
							t.Fatalf("%s: a read that ends at byte %d gives %q again and again", name, at, text)
						}
						got.WriteString(text)
						raw, spill = raw[consumed:], rest
					}
					t.Fatalf("%s: a read that ends at byte %d never ends", name, at)
				}
				read(want[:at], false)
				read(want[at:], false)
				read("", true)
				if got.String() != want {
					t.Fatalf("%s: a read that ends at byte %d gives %q, want %q", name, at, got.String(), want)
				}
			}
		}
	}
}

// TestAHeldSecretStaysWhole ends a read at a secret that could still grow into a longer one, also
// with a cut character after it. No part of the secret leaves in the clear.
func TestAHeldSecretStaysWhole(t *testing.T) {
	t.Parallel()
	const secret = "sk-test-0123456789abcdefghijklmnopqrstuvwxyz"
	filter := &keeperFilter{secrets: []string{secret, secret + "-longer-value"}}
	s := &outputSender{opts: OutputOptions{Filter: filter.outputFilter()}}
	s.stream = s.opts.Filter.NewText()
	for _, reads := range [][]string{{"key " + secret, " \u2026 end"}, {"key " + secret + " \xe2", "\x80\xa6 end"}, {"key " + secret + "\xe2", "\x80\xa6 end"}} {
		var got strings.Builder
		var raw []byte
		spill := ""
		for i, more := range append(reads, "") {
			raw = append(raw, more...)
			for range 50 {
				text, consumed, rest, err := s.screenText(raw, spill, i == len(reads), maxOutputPiece)
				if err != nil {
					t.Fatal(err)
				}
				if text == "" {
					break
				}
				got.WriteString(text)
				raw, spill = raw[consumed:], rest
			}
		}
		if want := strings.ReplaceAll(strings.Join(reads, ""), secret, keeperRedacted); "key "+strings.TrimPrefix(got.String(), "key ") != want {
			t.Errorf("The reads %q give %q, want %q", reads, got.String(), want)
		}
	}
}
