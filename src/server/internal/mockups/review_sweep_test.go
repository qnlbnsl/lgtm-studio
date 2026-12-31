package mockups

import (
	"strings"

	"testing"
)

func TestReviewSweepOutcome(t *testing.T) {
	const report = `{"audit":{"total":2,"checked":2,"changed":true}}`
	for _, tc := range []struct {
		report, prior, want string
		picture             bool
	}{
		{report, "interactive", "viewed", true},
		{`{"audit":{"total":2,"checked":2,"changed":true,"controls":["Save"]}}`, "interactive", "interactive", true},
		{`{"audit":{"total":3,"checked":0,"external":1,"covered":2,"changed":false}}`, "viewed", "viewed", true},
		{report, "diagnostic:blocked:2:interactive", "diagnostic:blocked:2:viewed", true},
		{report, "viewed", "failed", false},
		{report, "runtime-failure", "runtime-failure", true},
		{report, "strict-console", "strict-console", false},
		{`{}`, "viewed", "failed", true},
		{`{"audit":{}}`, "viewed", "failed", true},
		{`{"audit":{"total":0,"checked":0,"changed":true}}`, "viewed", "failed", true},
		{`{"audit":{"total":2,"checked":1,"changed":true}}`, "viewed", "failed", true},
		{`{"audit":{"total":0,"checked":0,"changed":false}}`, "viewed", "viewed", true},
	} {
		raw := strings.Replace(tc.report, "{", `{"picture":{"height":950,"viewport":950,"scale":1},`, 1)
		if got := sweepOutcome([]byte(raw), tc.picture, tc.prior, ""); got != tc.want {
			t.Error(tc, got)
		}
	}
}

func TestReviewSweepCursor(t *testing.T) {
	s := New(Options{})
	pos := sweepPosition{Page: 1, Scroll: 520, Offset: 32, Manifest: "links"}
	cursor := s.sweepCursor("submitted", pos)
	if got, ok := s.sweepStart("submitted", cursor); !ok || got != pos {
		t.Fatal(got, ok)
	}
	if _, ok := s.sweepStart("revised", cursor); ok {
		t.Fatal("cursor moved to a different assignment")
	}
	if _, ok := s.sweepStart("submitted", "x"+cursor); ok {
		t.Fatal("accepted a fabricated offset")
	}
	if _, err := sweepPicture([]byte{0xff, 0xd8}); err == nil {
		t.Fatal("accepted a corrupt image")
	}
}

func TestReviewSweepSegments(t *testing.T) {
	const report = `{"picture":{"height":950,"viewport":950,"scale":1},"audit":{"total":33,"checked":1,"changed":true}}`
	if sweepOutcome([]byte(report), true, "interactive", "") != "failed" || sweepOutcome([]byte(report), true, "interactive", `{"Offset":32}`) != "viewed" {
		t.Fatal("an unchecked prefix was credited or an inspected suffix was lost")
	}
	if got := previewOutcome([]byte(`{"before":{"elements":1,"controls":["a Next"]}}`), 0, "", true); got != "viewed" {
		t.Fatal("opening a page of audited links invented a required button interaction", got)
	}
	const clicked = `{"linkOnly":true,"before":{"elements":3,"text":"Save"},"after":{"elements":4,"text":"Page"},"completed":1,"changes":[true]}`
	if got := previewOutcome([]byte(clicked), 1, "Click Save", true); got != "navigated" {
		t.Fatal("navigation excused a dead button", got)
	}
}

func TestReviewSweepScrollPanels(t *testing.T) {
	layout := strings.Repeat("a", 64)
	first := `{"picture":{"height":950,"viewport":950,"scale":1,"panes":2,"nextPane":1,"layout":"` + layout + `"}}`
	last := `{"picture":{"height":450,"viewport":280,"scale":1,"panes":2,"pane":1,"scroll":170,"layout":"` + layout + `"},"audit":{"total":0,"checked":0,"changed":false}}`
	if sweepOutcome([]byte(first), true, "viewed", "") != "viewed" {
		t.Fatal("missing panel continuation")
	}
	if sweepOutcome([]byte(last), true, "viewed", "") != "failed" || sweepOutcome([]byte(last), true, "viewed", `{"Pane":1,"Scroll":252,"Layout":"`+layout+`"}`) != "viewed" {
		t.Fatal("scroll panel skipped or rejected")
	}
}
