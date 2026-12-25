package mockups

import (
	"context"
	"errors"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

type designAnswer struct {
	kind linkv1.CallErrorKind
	err  error
}

func (a designAnswer) Call(context.Context, string, machinecalls.Request) (machinecalls.Result, error) {
	return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: a.kind}}}}, a.err
}

// A machine that does not answer in time has not said that the drawing is missing.
func TestUnansweredDesignFileIsNotMissing(t *testing.T) {
	for name, c := range map[string]struct {
		answer designAnswer
		want   error
	}{
		"no answer": {designAnswer{err: context.DeadlineExceeded}, errDesignUnread},
		"unread":    {designAnswer{kind: linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER}, errDesignUnread},
		"missing":   {designAnswer{kind: linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND}, errNoDesign},
	} {
		t.Run(name, func(t *testing.T) {
			s := &Service{options: Options{Machines: c.answer}}
			if _, _, err := s.uiDocument(t.Context(), &uiJob{Action: "check", Path: "design.fig", owner: place{machine: "machine", checkout: "/work"}}); !errors.Is(err, c.want) {
				t.Fatalf("The answer is %v, want %v.", err, c.want)
			}
		})
	}
}
