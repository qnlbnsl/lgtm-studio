package importscope

import (
	"slices"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestInventoryProposal(t *testing.T) {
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
