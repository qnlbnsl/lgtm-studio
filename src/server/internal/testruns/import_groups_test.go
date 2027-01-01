package testruns

import (
	"context"
	"slices"
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestDeferredPackageTouchWithBothProducts(t *testing.T) {
	t.Parallel()
	paths := map[string]bool{"src": true, "src/web": true}
	direct := Suite{Kind: "go", GoPackages: []string{"./src"}}
	if matchesDeferredSuite(direct, []string{"src/web/main.go"}, paths, false) {
		t.Fatal("a web task proposed the direct package")
	}
}

func TestSQLiteDirectAndNestedImportSuites(t *testing.T) {
	t.Parallel()
	const candidate = `{"suites":[
		{"key":"direct","kind":"go","go":{"packages":["./src"]}},
		{"key":"nested","kind":"go","go":{"packages":["./src/web/..."]}},
		{"key":"recursive","kind":"go","go":{"packages":["./src/..."]}},
		{"key":"both","kind":"go","go":{"packages":["./src","./src/web"]}}
	]}`
	discovery := &web.ImportDiscovery{TestDefinitionSha256: DefinitionDigest(candidate), SuiteScopes: []*web.ImportSuiteScope{
		{Key: "direct", Packages: []*web.ImportPackageScope{{Owners: []string{"src"}}}},
		{Key: "nested", Packages: []*web.ImportPackageScope{{Owners: []string{"src/web"}}}},
		{Key: "both", Packages: []*web.ImportPackageScope{{Owners: []string{"src"}}, {Owners: []string{"src/web"}}}},
	}}
	for _, tc := range []struct{ component, key, file, excluded string }{
		{"src", "direct", "src/main.go", "src/web/App.tsx"},
		{"src/web", "nested", "src/web/pages/App.tsx", "src/main.go"},
	} {
		t.Run(tc.component, func(t *testing.T) {
			t.Parallel()
			f := newSQLiteFixture(t)
			cells := []*web.ImportExtraChoice{
				{Component: tc.component, Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_NOW},
				{Component: tc.component, Part: web.ImportPart_IMPORT_PART_INTERFACE, Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
			}
			suites, _, err := ImportSuites(candidate, []string{tc.component}, discovery)
			if err != nil {
				t.Fatal(err)
			}
			if keys := ConsentedSuites(suites, cells); !slices.Equal(keys, []string{tc.key}) {
				t.Fatalf("Finish selected %v", keys)
			}
			cells[0].Timing = web.ImportExtraChoice_TIMING_AS_YOU_GO
			raw, err := protojson.Marshal(&web.ImportExtras{Cells: cells})
			if err != nil {
				t.Fatal(err)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind,branch,merge_target,import_extras)
 VALUES ('import',$1,'folder',$2,'lead','Import','Import','import','topic','main',$3)`, f.repository, f.agentMachine, string(raw)); err != nil {
					return err
				}
				text := candidate
				if err := StageImport(ctx, tx, "import", &text, nil, nil, ""); err != nil {
					return err
				}
				scope, err := importscope.ForWork(ctx, tx, f.project)
				if err != nil {
					return err
				}
				for _, cell := range cells {
					if scope.Component(tc.file, cell.Part) != tc.component || scope.Component(tc.excluded, cell.Part) != "" {
						t.Errorf("wrong deferred owner for %s and %s", tc.component, cell.Part)
					}
				}
				if err := RegisterTaskSuites(ctx, tx, f.project, []string{tc.file, tc.excluded}); err != nil {
					return err
				}
				var proposal string
				if err := tx.QueryRow(ctx, "SELECT definition FROM test_proposals").Scan(&proposal); err != nil {
					return err
				}
				got, err := ParseDefinition(proposal)
				if err != nil || len(got.Suites) != 1 || got.Suites[0].Key != tc.key {
					t.Errorf("wrong deferred suites: %s, %v", proposal, err)
				}
				return nil
			})
		})
	}
}
