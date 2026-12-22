package importscope

import (
	"slices"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestInventoryProposal(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name           string
		inv            Inventory
		proposed, want []string
	}{
		{"cleanup", Inventory{Design: true, Screens: true}, []string{"Remove stray builder report"}, []string{Design, Screens}},
		{"nothing proposed", Inventory{Design: true, Screens: true}, nil, []string{Design, Screens}},
		{"deduplicate", Inventory{Design: true, Screens: true}, []string{"Record Figma design", "Capture mockup screens", "Map fixtures"}, []string{Design, Screens, "Map fixtures"}},
		{"explicit skip", Inventory{Design: true, Screens: true, Choice: "skip"}, []string{"Capture screens", "Record existing design sources", "Map fixtures"}, []string{"Map fixtures"}},
		{"explicit include", Inventory{Choice: "include"}, nil, []string{Screens}},
		{"backend", Inventory{}, []string{"Delete old report"}, nil},
	} {
		if got := tc.inv.Proposal(tc.proposed); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	if visual(&web.RepositoryInventory{Mockups: []string{"docs/index.html"}}) {
		t.Fatal("documentation treated as an app")
	}
	if !visual(&web.RepositoryInventory{Components: []*web.ArchitectureComponent{{Name: "src/frontend"}}}) {
		t.Fatal("missed the website")
	}
}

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
