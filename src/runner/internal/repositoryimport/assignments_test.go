package repositoryimport

import (
	"slices"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestRunnerDiscoveryAssignments(t *testing.T) {
	choices := []string{"guide", "dependencies", "interface", "tests", "architecture"}
	for mask := 0; mask < 32; mask++ {
		var selected []string
		for i, k := range choices {
			if mask&(1<<i) != 0 {
				selected = append(selected, k)
			}
		}
		inv := &web.RepositoryInventory{Components: []*web.ArchitectureComponent{{Name: "app"}}, Discovery: &web.ImportDiscovery{Facts: []*web.ImportFact{{Kind: "product", Source: "app/main.go"}}}}
		AssignDiscovery(inv, selected)
		if inv.Discovery.WaitForScope != (mask == 0) {
			t.Fatal("incorrect launch decision", mask)
		}
		got := map[string]string{}
		for _, r := range inv.Discovery.Assignments {
			if got[r.Part] != "" {
				t.Fatal("duplicate")
			}
			got[r.Part] = r.State
		}
		for _, part := range []string{"products", "dependencies", "interface", "tests", "architecture"} {
			want := mask == 0 || part == "products" || slices.Contains(selected, part) || part == "dependencies" && (slices.Contains(selected, "tests") || slices.Contains(selected, "interface"))
			if (got[part] != "") != want || part != "architecture" && got[part] == "pending" {
				t.Fatal(mask, part, got)
			}
		}
	}
	inv := &web.RepositoryInventory{Partial: true, Discovery: &web.ImportDiscovery{}}
	AssignDiscovery(inv, []string{"guide"})
	if a := inv.Discovery.Assignments[0]; a.State != "pending" || a.Detail == "" || a.SingleProduct {
		t.Fatal(a)
	}
}

func TestRunnerDiscoveryGapsSurviveFitting(t *testing.T) {
	for _, inv := range []*web.RepositoryInventory{{}, {Partial: true}, {Components: []*web.ArchitectureComponent{{Name: "app"}}}} {
		AssignDiscovery(inv, nil)
		if len(inv.Discovery.Assignments) != 5 {
			t.Fatal(inv)
		}
		for _, part := range inv.Discovery.Assignments {
			if part.State != "pending" || part.SingleProduct || part.Part != "architecture" && part.Detail == "" {
				t.Fatal(part)
			}
		}
	}
	inv := &web.RepositoryInventory{Components: []*web.ArchitectureComponent{{Name: "app"}}, Discovery: &web.ImportDiscovery{Facts: []*web.ImportFact{{Kind: "product", Source: "app/main.go"}}, Questions: []string{"Choose the package manager for tests because several lockfiles are present."}}}
	AssignDiscovery(inv, nil)
	for _, part := range inv.Discovery.Assignments {
		want := part.Part == "architecture" || part.Part == "dependencies"
		if (part.State == "pending") != want {
			t.Fatal(part)
		}
	}
	inv.Discovery.Questions = nil
	inv.Components[0].TestsPartial = true
	AssignDiscovery(inv, []string{"tests"})
	if len(inv.Discovery.Assignments) != 3 || inv.Discovery.Assignments[2].State != "pending" || !inv.Discovery.Assignments[0].SingleProduct {
		t.Fatal(inv)
	}
	for i := 0; i < 500; i++ {
		inv.Discovery.Facts = append(inv.Discovery.Facts, &web.ImportFact{Kind: "product", Source: "app/extra.go"})
	}
	FitDiscovery(inv.Discovery, 512)
	if proto.Size(inv.Discovery) > 512 || len(inv.Discovery.Questions) == 0 || len(inv.Discovery.Assignments) != 3 {
		t.Fatal(inv.Discovery)
	}
	for _, part := range inv.Discovery.Assignments {
		if part.State != "pending" || part.Detail == "" || part.SingleProduct {
			t.Fatal(part)
		}
	}
	before := proto.CloneOf(inv.Discovery)
	FitDiscovery(inv.Discovery, 512)
	if !proto.Equal(inv.Discovery, before) {
		t.Fatal("repeated fitting mutated discovery")
	}
}
