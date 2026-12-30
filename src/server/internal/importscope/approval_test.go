package importscope

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestMalformedDeclarations(t *testing.T) {
	t.Parallel()
	choice := Choice{Direct: true, inventory: &web.RepositoryInventory{Components: []*web.ArchitectureComponent{{Name: "src/site"}}}}
	for _, tc := range []struct {
		name  string
		cells []*link.StatementCell
		want  string
	}{
		{"empty", nil, "statements[2] declares no scope."},
		{"unknown component", []*link.StatementCell{{Component: "src/sites", Part: web.ImportPart_IMPORT_PART_INTERFACE}}, `statements[2] declares "src/sites", which is no component of the inventory in read_import_extras.`},
		{"another part", []*link.StatementCell{{Component: "src/site", Part: web.ImportPart_IMPORT_PART_WORKSPACE}}, "statements[2] declares a cell without the part tests or interface."},
	} {
		got := choice.Declaration("statements[2]", Requirement{Scope: &link.StatementScope{Cells: tc.cells}})
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: got %q, want prefix %q", tc.name, got, tc.want)
		}
	}
}
