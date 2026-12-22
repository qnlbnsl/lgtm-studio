package importscope

import (
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestSetupProblemRequiresConclusiveRead(t *testing.T) {
	t.Parallel()
	const (
		missing = web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING
		valid   = web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID
		head    = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	for _, inv := range []*web.RepositoryInventory{
		nil, {Head: head}, {SetupRead: missing}, {Head: head, SetupRead: valid},
		{Head: head, SetupRead: missing, Summary: "Contradictory"},
		{Head: head, SetupRead: missing, Invalid: true},
		{Head: head, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID},
		{Head: head, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE},
		{Head: head, SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNSUPPORTED},
		{SetupRead: web.RepositorySetupRead_REPOSITORY_SETUP_READ_NO_COMMIT},
		{Head: head, SetupRead: 999},
	} {
		if SetupProblem(inv) == "" {
			t.Errorf("permitted an uncertain setup: %v", inv)
		}
	}
	for _, inv := range []*web.RepositoryInventory{
		{Head: head, SetupRead: missing, Partial: true},
		{Head: head, SetupRead: valid, Summary: "Saved", Partial: true},
	} {
		if problem := SetupProblem(inv); problem != "" {
			t.Errorf("blocked a conclusive read: %s", problem)
		}
	}
}
