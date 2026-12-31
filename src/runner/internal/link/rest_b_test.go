package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestStartIdentityIsChecked(t *testing.T) {
	t.Parallel()
	start := sprint5StartCommand(1, 1, "/work/repository")
	start.GetStartAgent().GitIdentity = &linkv1.GitIdentity{Name: "Maya Okafor", Email: "1+maya@users.noreply.github.com"}
	start.GetStartAgent().RemoveCredits = true
	if kind, err := runnerCommandKind(start); err != nil || kind != runnerStart {
		t.Fatalf("a start with a valid identity: %v %v", kind, err)
	}
	start.GetStartAgent().GitIdentity = &linkv1.GitIdentity{Name: "Maya\nOkafor", Email: "maya@example.invalid"}
	if _, err := runnerCommandKind(start); err != ErrInvalidCommand {
		t.Fatalf("a start with a line break in its identity: %v", err)
	}
}
