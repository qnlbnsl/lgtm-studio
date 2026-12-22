package testruns

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestAgentPresetCanBeReplacedByAnApprovedFile(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_agent_preset")
	source := uploadPresetSource(t, f, "a", "go.mod", "go-darwin")
	run := runWithPreset(t, f, source)
	assertPresetLegs(t, run, "go/linux", "go/macos")
	settings := getPresetSettings(t, f)
	assertPresetSettings(t, settings, run, "go")

	// Even a file with the same bytes as the preset is a proposal until the owner approves it.
	withFile := uploadPresetSource(t, f, "b", "go.mod", "go-darwin")
	withFile.Definition = settings.Definition
	second := runWithPreset(t, f, withFile)
	proposals := getPresetSettings(t, f).GetProposals()
	if !second.GetDefinitionDiffers() || len(proposals) != 1 ||
		proposals[0].GetDefinition() != settings.GetDefinition() || proposals[0].GetRunId() != second.GetId() {
		t.Fatalf("the matching file did not become a proposal for the run: %v", proposals)
	}
	_, err := f.part.DecideTestProposal(t.Context(), request(f, &lgtmv1.DecideTestProposalRequest{
		ProposalId: proposals[0].GetId(), Approve: true,
	}))
	if err != nil {
		t.Fatal(err)
	}

	python := uploadPresetSource(t, f, "c", "pyproject.toml", "uv.lock")
	later := runWithPreset(t, f, python)
	assertPresetLegs(t, later, "go/linux", "go/macos")
	fileSettings := getPresetSettings(t, f)
	if fileSettings.GetSource() != lgtmv1.TestDefinitionSource_TEST_DEFINITION_SOURCE_FILE ||
		fileSettings.GetDefinitionSha256() != run.GetDefinitionSha256() {
		t.Fatalf("the approved file did not supersede the preset: %v", fileSettings)
	}
}

func TestPresetSettingsFollowSourceMarkers(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_latest_preset")
	first := runWithPreset(t, f, uploadPresetSource(t, f, "a", "go.mod"))
	assertPresetSettings(t, getPresetSettings(t, f), first, "go")

	second := runWithPreset(t, f, uploadPresetSource(t, f, "b", "package.json", "playwright", "package-lock.json", "requirements.txt"))
	assertPresetLegs(t, second, "browser/linux", "python/linux")
	assertPresetSettings(t, getPresetSettings(t, f), second, "browser", "python")
	old := f.run(t, first.GetId())
	assertPresetLegs(t, old, "go/linux")
	if old.GetDefinitionSha256() != first.GetDefinitionSha256() {
		t.Fatal("a newer preset changed the definition frozen on an older run")
	}

	unknown := uploadPresetSource(t, f, "c", "package.json")
	unknown.Definition = proto.String(goDefinition)
	_, err := f.runTests(t, unknown)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION {
		t.Fatalf("unmatched markers returned %v, want NO_TEST_DEFINITION", err)
	}
	cleared := getPresetSettings(t, f)
	if cleared.Definition != nil || cleared.GetSource() != lgtmv1.TestDefinitionSource_TEST_DEFINITION_SOURCE_UNSPECIFIED ||
		len(cleared.GetProposals()) != 1 || cleared.GetProposals()[0].GetRunId() != "" {
		t.Fatalf("unmatched markers should clear the preset and keep the proposal: %v", cleared)
	}
}

func TestOwnerRunSelectsPresetFromPackedBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_owner_preset")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT folder_id, repository_id, machine_id, '/checkout' FROM projects WHERE id = $1`, f.project); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE projects SET kind = 'repository', merge_target = NULL WHERE id = $1`, f.project)
		return err
	})
	state := link.NewState(f.store, f.part.registry, link.NewHub())
	if err := f.part.Register(state); err != nil {
		t.Fatal(err)
	}
	stream, err := state.BecomeCurrent(t.Context(), f.agentMachine, newID(t), "127.0.0.1",
		link.RunAnnouncement{ID: newID(t), FirstEventNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	started, err := f.part.StartTestRun(t.Context(), request(f, &lgtmv1.StartTestRunRequest{
		RepositoryId: f.repository, Suites: []string{"python"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	runID := started.Msg.GetRun().GetId()
	source := &linkv1.TestSource{TreeId: strings.Repeat("b", 40), Commit: proto.String(strings.Repeat("c", 40)),
		Markers: []string{"pyproject.toml", "uv.lock"}}
	data := []byte("source")
	header := f.header(source.GetTreeId(), data)
	header.Owner = &linkv1.TestSourceHeader_RunId{RunId: runID}
	if _, err := f.upload(t, header, data); err != nil {
		t.Fatal(err)
	}
	applied, err := state.ApplyEvent(t.Context(), f.agentMachine, stream.ID, &linkv1.Event{
		Number: stream.Mark + 1,
		Report: &linkv1.Event_TestSourcePacked{TestSourcePacked: &linkv1.TestSourcePacked{
			RunId: runID, Result: &linkv1.TestSourcePacked_Source{Source: source},
			SizeBytes: header.GetSizeBytes(), Sha256: header.GetSha256(),
		}},
	})
	if err != nil || !applied.Applied {
		t.Fatalf("the packing report was not applied: %v, %v", applied, err)
	}
	run := f.run(t, runID)
	assertPresetLegs(t, run, "python/linux")
	if run.GetCommit() != source.GetCommit() || run.GetScope() != lgtmv1.TestScope_TEST_SCOPE_ALL {
		t.Fatalf("the owner run did not use the packed base: %v", run)
	}
	assertPresetSettings(t, getPresetSettings(t, f), run, "python")
}

func uploadPresetSource(t *testing.T, f *fixture, char string, markers ...string) *linkv1.TestSource {
	t.Helper()
	data := []byte("source")
	tree := strings.Repeat(char, 40)
	if _, err := f.upload(t, f.header(tree, data), data); err != nil {
		t.Fatal(err)
	}
	return &linkv1.TestSource{TreeId: tree, Markers: markers}
}

func runWithPreset(t *testing.T, f *fixture, source *linkv1.TestSource) *lgtmv1.TestRun {
	t.Helper()
	result, err := f.runTests(t, source)
	if err != nil {
		t.Fatalf("run_tests with markers %q failed: %v", source.GetMarkers(), err)
	}
	return f.run(t, result.GetRunId())
}

func getPresetSettings(t *testing.T, f *fixture) *lgtmv1.GetTestSettingsResponse {
	t.Helper()
	settings, err := f.part.GetTestSettings(t.Context(), connect.NewRequest(&lgtmv1.GetTestSettingsRequest{RepositoryId: f.repository}))
	if err != nil {
		t.Fatal(err)
	}
	return settings.Msg
}

func assertPresetLegs(t *testing.T, run *lgtmv1.TestRun, want ...string) {
	t.Helper()
	var legs []string
	for _, leg := range run.GetLegs() {
		legs = append(legs, leg.GetSuiteKey()+"/"+leg.GetOs())
	}
	if !slices.Equal(legs, want) {
		t.Fatalf("legs are %v, want %v", legs, want)
	}
}

func assertPresetSettings(t *testing.T, settings *lgtmv1.GetTestSettingsResponse, run *lgtmv1.TestRun, want ...string) {
	t.Helper()
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(settings.GetDefinition())))
	if settings.GetSource() != lgtmv1.TestDefinitionSource_TEST_DEFINITION_SOURCE_PRESET ||
		settings.GetDefinitionSha256() != digest || run.GetDefinitionSha256() != digest {
		t.Fatalf("the settings and the run do not share a preset definition: settings %v, run %v", settings, run)
	}
	var budgets []string
	for _, budget := range settings.GetBudgets() {
		budgets = append(budgets, budget.GetSuiteKey())
		wantSeconds := uint32(20)
		if budget.GetSuiteKey() == "browser" {
			wantSeconds = 120
		}
		if budget.GetTestBudgetSeconds() != wantSeconds || budget.SuiteBudgetSeconds != nil {
			t.Errorf("the shipped suite has an unexpected default budget: %v", budget)
		}
	}
	if !slices.Equal(budgets, want) {
		t.Fatalf("budget suites are %v, want %v", budgets, want)
	}
}

func TestCommandBudgets(t *testing.T) {
	t.Parallel()
	def, err := ParseDefinition(`{"suites":[{"key":"web","kind":"command","command":{"whole":"pnpm test"}},{"key":"browser","kind":"command","command":{"list":"list","run":"check {item}"}},{"key":"unit","kind":"go"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []uint32{1800, 120, 20} {
		if got := defaultBudget(def.Suites[i]); got != want {
			t.Errorf("suite %s got %d seconds, want %d", def.Suites[i].Key, got, want)
		}
	}
}
