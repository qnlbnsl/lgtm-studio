package graph

import (
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestAFileThatNothingUsesIsReported follows Floorplan's health check: one file of shipped code that
// no other file imports, and that is no entry point, gives one unused-file finding. Entry points,
// the other files of a used Go package, type declarations and files marked as scripts never do.
func TestAFileThatNothingUsesIsReported(t *testing.T) {
	t.Parallel()
	code := linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	main := scanFile("web/src/main.tsx", code, "tsx", "web", 20)
	main.Imports = []*linkv1.ArchitectureScanImport{scanImport("./cart", 1, "web/src/cart.ts")}
	cart := scanFile("web/src/cart.ts", code, "ts", "web", 20)
	orphan := scanFile("web/src/old-banner.ts", code, "ts", "web", 20)
	types := scanFile("web/src/env.d.ts", code, "ts", "web", 5)
	script := scanFile("web/src/seed.ts", code, "ts", "web", 5)
	script.Hints = []string{"script"}
	server := scanFile("server/main.go", code, "go", "server", 20)
	server.Imports = []*linkv1.ArchitectureScanImport{scanImport("shop/server/orders", 3, "server/orders/store.go")}
	store := scanFile("server/orders/store.go", code, "go", "server", 20)
	sibling := scanFile("server/orders/rows.go", code, "go", "server", 20)
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: "r1", Fingerprint: "fp",
		Files: []*linkv1.ArchitectureScanFile{main, cart, orphan, types, script, server, store, sibling},
		Processes: []*linkv1.ArchitectureScanProcess{
			{Id: "web", Name: "Website", Kind: "website", EntryPath: "web/src/main.tsx", Folder: "web"},
			{Id: "server", Name: "Server", Kind: "server", EntryPath: "server/main.go", Folder: "server"},
		}}
	g, err := Build(Input{Scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	var unused []string
	for _, f := range g.Summary().GetFindings() {
		if f.GetKind() == "unused_file" {
			unused = append(unused, f.GetItemIds()...)
			if f.GetSeverity() != 1 || len(f.GetEvidence()) != 1 || f.GetTitle() != "old-banner.ts is used by nothing" {
				t.Errorf("The unused-file finding is not a note with its file: %v", f)
			}
		}
	}
	if !slices.Equal(unused, []string{"f:web/src/old-banner.ts"}) {
		t.Fatalf("Unused files: %v, want only the old banner", unused)
	}
}
