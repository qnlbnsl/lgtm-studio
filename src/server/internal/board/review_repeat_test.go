package board

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestReviewRepeatedRequests(t *testing.T) {
	for _, tc := range []struct {
		name, first, second string
		broadcast           bool
		wantWake            bool
	}{
		{"UnrelatedNote", "Merge the parser.", "Merge the parser.", true, false},
		{"OppositeOperator", "Should the limit be x < 10?", "Should the limit be x > 10?", false, true},
		{"OppositeChange", "Please apply +5 to the offset.", "Please apply -5 to the offset.", false, true},
		{"SameAction", "Merge the parser.", "MERGE the parser!", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			var wakes wakeRecorder
			wakes.install(f)
			send := func(text string) error {
				_, err := f.post(builder1, &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_REQUEST, Text: text, ActionRequired: true})
				return err
			}
			if err := send(tc.first); err != nil || len(wakes.take()) != 1 {
				t.Fatalf("initial request: %v", err)
			}
			if tc.broadcast {
				if _, err := f.post(lead, &linkv1.PostRequest{ToTeam: true, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "The dashboard docs have moved."}); err != nil || len(wakes.take()) != 0 {
					t.Fatalf("broadcast: %v", err)
				}
			}
			err := send(tc.second)
			got := wakes.take()
			if tc.wantWake {
				if err != nil || len(got) != 1 {
					t.Fatalf("Different action was suppressed: %v, wakes %v", err, got)
				}
			} else if !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) || len(got) != 0 {
				t.Fatalf("Duplicate action delivered: %v, wakes %v", err, got)
			}
		})
	}
}
