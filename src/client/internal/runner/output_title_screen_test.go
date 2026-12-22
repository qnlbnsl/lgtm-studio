package runner

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Issue 1755: a long title is cut to its display length. A registered value that crosses the cut
// is masked before the cut, so no part of it stays in the title.
func TestSprint5TitleCutAfterScreening(t *testing.T) {
	t.Parallel()
	const secret = "fixture-sign-in-value-0123456789"
	cases := []struct {
		name  string
		limit int
		frame func(title string) string
		shown func(*linkv1.ThreadOutput) string
	}{
		{
			name: "tool title", limit: outputTitleLimit,
			frame: func(title string) string {
				return outputUpdate(`{"sessionUpdate":"tool_call","toolCallId":"fixture-tool","status":"in_progress","title":` + outputJSON(title) + "}")
			},
			shown: func(row *linkv1.ThreadOutput) string { return row.GetTool().GetTitle() },
		},
		{
			name: "permission subject", limit: outputSubjectLimit,
			frame: func(title string) string {
				return `{"jsonrpc":"2.0","id":1,"method":"session/request_permission","params":{"sessionId":"fixture-session","options":[],"toolCall":{"title":` +
					outputJSON(title) + "}}}\n"
			},
			shown: func(row *linkv1.ThreadOutput) string { return row.GetNote().GetSubject() },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// The value starts four bytes before the cut of the ellipsis and runs past the limit.
			title := strings.Repeat("x", c.limit-len(outputEllipsis)-4) + secret + strings.Repeat("y", 2000)
			rows := runScreenedOutput(t, secret, c.frame(title))
			if len(rows) != 1 {
				t.Fatalf("the frame produced %d rows, want 1", len(rows))
			}
			shown := c.shown(rows[0])
			if !strings.HasSuffix(shown, outputEllipsis) || len(shown) > c.limit {
				t.Errorf("the shown title has %d bytes and ellipsis %t, want at most %d bytes with an ellipsis",
					len(shown), strings.HasSuffix(shown, outputEllipsis), c.limit)
			}
			if strings.Contains(shown, secret[:4]) {
				t.Errorf("the shown title ends in %q, a part of the registered value", shown[max(0, len(shown)-16):])
			}
		})
	}
}

// runScreenedOutput runs one script through RunOutput with a filter that knows the secret, and
// returns the rows before the closing text.
func runScreenedOutput(t *testing.T, secret, script string) (rows []*linkv1.ThreadOutput) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		var recorded outputEventRecorder
		opts := outputFixtureOptions(&recorded)
		var filter keeperFilter
		filter.add([][]byte{[]byte(secret)})
		opts.Filter = filter.outputFilter()
		const tail = "text after the visible frames"
		input := bufio.NewReaderSize(strings.NewReader(script+outputTextFrame(tail)), 4096)
		if err := RunOutput(ctx, input, opts); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("the output ended with %v", err)
		}
		events := recorded.snapshot()
		if len(events) == 0 {
			t.Fatal("the reader did not number any rows")
		}
		for _, event := range events[:len(events)-1] {
			rows = append(rows, event.GetThreadOutput())
		}
	})
	return rows
}
