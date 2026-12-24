package agents

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const harnessChoicesTopic = "harness_choices"

func TestAgentHarnessChoiceReports(t *testing.T) {
	t.Parallel()
	t.Run("InventoryAndNewestResult", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		requireRecordsWrite(t, f.db.Migrate(t.Context(), machines.Migrations(), Migrations(), workflow.Migrations(), projects.Migrations(), link.Migrations()), "The fixture could not migrate the Link schema.")
		f.service.commands = link.NewState(f.db, f.registry, nil)
		machine, other := f.machine(t), f.machine(t)
		f.fixtureStudioSignIn(recordsID(t))
		found := func(machineID string, entries ...*linkv1.Harness) int64 {
			t.Helper()
			head := recordsFeedHead(t, f.observer)
			err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
				return f.service.ApplyHarnessesFound(ctx, tx, machineID, &linkv1.HarnessesFound{Harnesses: entries})
			})
			requireRecordsWrite(t, err, "Applying a harness inventory failed.")
			return head
		}
		installed := &linkv1.Harness{Name: "claude", Version: proto.String("1.2")}
		noVersion := &linkv1.Harness{Name: "claude"}
		emptyVersion := &linkv1.Harness{Name: "claude", Version: proto.String("")}
		unsupported := &linkv1.Harness{Name: "unknown", Version: proto.String("2.3")}

		head := found(machine, noVersion, installed, installed, unsupported)
		firstCommand := requireDescribeCommands(t, f, machine, 1)[0]
		pending := readScriptedChoice(t, f, machine, true)
		if pending.GetResult() != nil {
			t.Error("The first installed pair must be visible with no result arm.")
		}
		requireChoiceReferences(t, f, head, []string{"", pending.GetId(), "saved"})
		requireRecordsChoiceRefusal(t, f, recordsLead(t, machine))

		description := scriptedCutDescription(t)
		head = applyScriptedDescription(t, f, machine, describedHarness(firstCommand, description))
		requireCutChoice(t, readScriptedChoice(t, f, machine, true), pending.GetId(), description)
		requireChoiceReferences(t, f, head, []string{"", pending.GetId(), "saved"})
		cut := readScriptedChoice(t, f, machine, true)
		lead := recordsLead(t, machine)
		lead.ModelId, lead.EffortId = proto.String("z-model"), proto.String("z-effort")
		requireRecordsWrite(t, f.create(t, lead, initialRecordsGoal, recordsID(t)), "The saved cut choice could not start a lead with its retained model and effort.")

		found(machine, installed)
		secondCommand := requireDescribeCommands(t, f, machine, 2)[1]
		if !proto.Equal(readScriptedChoice(t, f, machine, true), cut) {
			t.Error("Requesting a new description changed the previous usable choice.")
		}
		refuse := func(command string) *linkv1.HarnessDescribed {
			return &linkv1.HarnessDescribed{
				CommandId: command, Harness: "claude",
				Result: &linkv1.HarnessDescribed_Failure{Failure: linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING},
			}
		}
		head = applyScriptedDescription(t, f, machine, refuse(firstCommand))
		requireChoiceReferences(t, f, head)
		if !proto.Equal(readScriptedChoice(t, f, machine, true), cut) {
			t.Error("A stale refusal replaced the previous usable choice.")
		}
		found(other, installed)
		otherCommand := requireDescribeCommands(t, f, other, 1)[0]
		head = applyScriptedDescription(t, f, other, refuse(secondCommand))
		requireChoiceReferences(t, f, head)
		if readScriptedChoice(t, f, other, true).GetResult() != nil {
			t.Error("A report from another machine changed its pending choice.")
		}

		head = applyScriptedDescription(t, f, machine, refuse(secondCommand))
		refusal := readScriptedChoice(t, f, machine, true)
		if refusal.GetId() != pending.GetId() || refusal.GetFailure() != webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING {
			t.Error("The newest refusal did not replace the result at the stable identifier.")
		}
		requireChoiceReferences(t, f, head, []string{"", pending.GetId(), "saved"})
		head = applyScriptedDescription(t, f, machine, describedHarness(firstCommand, description))
		requireChoiceReferences(t, f, head)
		if !proto.Equal(readScriptedChoice(t, f, machine, true), refusal) {
			t.Error("A stale description replaced the newest refusal.")
		}
		requireRecordsChoiceRefusal(t, f, recordsLead(t, machine))

		head = found(machine, noVersion, emptyVersion, unsupported)
		removed := readScriptedChoice(t, f, machine, false)
		if removed.GetId() != pending.GetId() || removed.GetResult() != nil {
			t.Error("Inventory removal did not invalidate the result while retaining the pair identity.")
		}
		requireDescribeCommands(t, f, machine, 2)
		requireChoiceReferences(t, f, head, []string{"", pending.GetId(), "removed"})
		head = applyScriptedDescription(t, f, machine, describedHarness(secondCommand, description))
		requireChoiceReferences(t, f, head)
		readScriptedChoice(t, f, machine, false)

		head = found(machine, installed)
		thirdCommand := requireDescribeCommands(t, f, machine, 3)[2]
		reopened := readScriptedChoice(t, f, machine, true)
		if !proto.Equal(reopened, pending) {
			t.Error("Rediscovery did not restore the same pending pair.")
		}
		requireChoiceReferences(t, f, head, []string{"", pending.GetId(), "saved"})
		head = applyScriptedDescription(t, f, machine, refuse(secondCommand))
		requireChoiceReferences(t, f, head)
		if !proto.Equal(readScriptedChoice(t, f, machine, true), pending) {
			t.Error("A report from before rediscovery filled the new pending choice.")
		}
		applyScriptedDescription(t, f, machine, describedHarness(thirdCommand, description))
		requireCutChoice(t, readScriptedChoice(t, f, machine, true), pending.GetId(), description)
		applyScriptedDescription(t, f, other, describedHarness(otherCommand, description))
		if readScriptedChoice(t, f, other, true).GetId() == pending.GetId() {
			t.Error("Two machine and harness pairs shared a choice identifier.")
		}
	})

	t.Run("FourInstalledHarnesses", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		requireRecordsWrite(t, f.db.Migrate(t.Context(), machines.Migrations(), Migrations(), workflow.Migrations(), projects.Migrations(), link.Migrations()), "The fixture could not migrate the Link schema.")
		f.service.commands = link.NewState(f.db, f.registry, nil)
		machine := f.machine(t)
		requireRecordsWrite(t, f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			return f.service.ApplyHarnessesFound(ctx, tx, machine, &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
				{Name: "cursor", Version: proto.String("2.3")},
				{Name: "antigravity", Version: proto.String("1.5.23")},
				{Name: "unknown", Version: proto.String("2.3")},
				{Name: "codex", Version: proto.String("2.3")},
				{Name: "claude", Version: proto.String("2.3")},
			}})
		}), "Applying a four-harness inventory failed.")
		requireHarnessDescribeCommands(t, f, machine, "claude", "codex", "antigravity", "cursor")
	})

	t.Run("AcceptedCutDescription", func(t *testing.T) {
		t.Parallel()
		f := newLeadRecordsFixture(t)
		machine := f.machine(t)
		pending := &webv1.HarnessChoice{Id: recordsID(t), RunnerId: machine, Harness: "claude"}
		savedChoiceDouble(t, f, pending, true, nil)
		command := storetest.Scalar[string](t, f.observer, "SELECT describe_command_id FROM harness_choices WHERE id = $1", pending.GetId())
		description := scriptedCutDescription(t)
		head := applyScriptedDescription(t, f, machine, describedHarness(command, description))
		requireCutChoice(t, readScriptedChoice(t, f, machine, true), pending.GetId(), description)
		requireChoiceReferences(t, f, head, []string{"", pending.GetId(), "saved"})
	})

	for _, tc := range []struct {
		name        string
		description *linkv1.HarnessDescription
		failure     webv1.HarnessDescriptionFailure
	}{
		{"SignedOutWithoutChoices", &linkv1.HarnessDescription{AdapterVersion: "1.0"}, webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
		{"SignedOutWithChoices", &linkv1.HarnessDescription{AdapterVersion: "1.0", Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic"}}}, 0},
		{"SignedInWithoutAuto", &linkv1.HarnessDescription{AdapterVersion: "1.0", SignedIn: true, Modes: []*linkv1.HarnessOption{{Id: "plan", Label: "Plan"}}}, webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER},
		{"SignedInWithoutBase", &linkv1.HarnessDescription{SignedIn: true, Modes: []*linkv1.HarnessOption{{Id: "auto", Label: "Automatic"}}}, webv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLeadRecordsFixture(t)
			machine := f.machine(t)
			usable := f.saveChoice(t, machine)
			command := storetest.Scalar[string](t, f.observer, "SELECT describe_command_id FROM harness_choices WHERE id = $1", usable.GetId())
			head := applyScriptedDescription(t, f, machine, describedHarness(command, tc.description))
			replacement := readScriptedChoice(t, f, machine, true)
			if replacement.GetId() != usable.GetId() || replacement.GetResult() == nil || replacement.GetDescription().GetSignedIn() {
				t.Error("The matching unusable description did not replace the previous usable result at the stable identifier.")
			}
			if tc.failure != 0 && replacement.GetFailure() != tc.failure {
				t.Error("The unusable description did not map to the contracted refusal.")
			}
			requireChoiceReferences(t, f, head, []string{"", usable.GetId(), "saved"})
			requireRecordsChoiceRefusal(t, f, recordsLead(t, machine))
		})
	}
}

func requireDescribeCommands(t *testing.T, f *leadRecordsFixture, machine string, count int) []string {
	t.Helper()
	return requireHarnessDescribeCommands(t, f, machine, slices.Repeat([]string{"claude"}, count)...)
}

func requireHarnessDescribeCommands(t *testing.T, f *leadRecordsFixture, machine string, harnesses ...string) []string {
	t.Helper()
	ids := storetest.Rows[string](t, f.observer, "SELECT id FROM link_commands WHERE machine_id = $1 ORDER BY seq", machine)
	if len(ids) != len(harnesses) {
		t.Fatalf("The machine has %d description commands, want %d.", len(ids), len(harnesses))
	}
	for i, id := range ids {
		if !storetest.Scalar[bool](t, f.observer, "SELECT action = 'describe_harness' AND expires_at - created_at = interval '5 minutes' FROM link_commands WHERE id = $1", id) {
			t.Error("The inventory did not enqueue a five-minute DescribeHarness.")
		}
		data := storetest.Scalar[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE id = $1", id)
		var command linkv1.Command
		harness := harnesses[i]
		if proto.Unmarshal(data, &command) != nil || command.GetDescribeHarness().GetHarness() != harness {
			t.Errorf("The stored command at position %d did not ask to describe %s.", i, harness)
		}
	}
	return ids
}

func readScriptedChoice(t *testing.T, f *leadRecordsFixture, machine string, present bool) *webv1.HarnessChoice {
	t.Helper()
	var id string
	var visible bool
	var result []byte
	err := f.observer.QueryRow(t.Context(), "SELECT id, present, result FROM harness_choices WHERE machine_id = $1 AND harness = 'claude'", machine).Scan(&id, &visible, &result)
	if err != nil || id == "" || visible != present {
		t.Fatalf("The stable choice row could not be read with visibility %t.", present)
	}
	var choice webv1.HarnessChoice
	if proto.Unmarshal(result, &choice) != nil {
		t.Fatal("The stored website choice could not be decoded.")
	}
	choice.Id, choice.RunnerId, choice.Harness = id, machine, "claude"
	return &choice
}

func applyScriptedDescription(t *testing.T, f *leadRecordsFixture, machine string, report *linkv1.HarnessDescribed) int64 {
	t.Helper()
	head := recordsFeedHead(t, f.observer)
	err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.ApplyHarnessDescribed(ctx, tx, machine, report)
	})
	requireRecordsWrite(t, err, "Applying a harness description failed.")
	return head
}

func describedHarness(command string, description *linkv1.HarnessDescription) *linkv1.HarnessDescribed {
	return &linkv1.HarnessDescribed{
		CommandId: command, Harness: "claude",
		Result: &linkv1.HarnessDescribed_Description{Description: description},
	}
}

func requireChoiceReferences(t *testing.T, f *leadRecordsFixture, after int64, want ...[]string) {
	t.Helper()
	got := storetest.Rows[[]string](t, f.observer, `
SELECT ARRAY[scope, key, change] FROM feed
WHERE topic = $1 AND position > $2 ORDER BY position`, harnessChoicesTopic, after)
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
		t.Errorf("The write published %d choice references, want %d with the contracted scope, stable identifier and change.", len(got), len(want))
	}
}

func scriptedCutDescription(t *testing.T) *linkv1.HarnessDescription {
	t.Helper()
	const budget = 32_768
	d := &linkv1.HarnessDescription{
		AdapterVersion: "1.0", SignedIn: true, Cut: true,
		Modes:               []*linkv1.HarnessOption{{Id: "plan", Label: "Plan"}, {Id: "auto", Label: "Automatic"}},
		DefaultModelEfforts: []*linkv1.HarnessOption{{Id: "z-default", Label: "First"}, {Id: "a-default", Label: "Second"}},
		Models: []*linkv1.HarnessModel{
			{Id: "z-model", Label: "First model", Efforts: []*linkv1.HarnessOption{{Id: "z-effort", Label: "First"}, {Id: "a-effort", Label: "Second"}}},
			{Id: "a-model", Label: "Second model"},
		},
	}
	// Add complete models with bounded identifiers and labels until the final model can fill the remaining bytes.
	for i := 0; ; i++ {
		before := proto.Size(d)
		model := &linkv1.HarnessModel{Id: fmt.Sprintf("model-%03d", i), Label: strings.Repeat("x", 128)}
		d.Models = append(d.Models, model)
		// Leave room for a complete final model even when the remaining space is near a model boundary.
		if proto.Size(d) <= budget-32 {
			continue
		}
		for extra := 0; extra <= 32; extra++ {
			d.AdapterVersion = "1.0" + strings.Repeat("v", extra)
			for n := 1; n <= 128; n++ {
				model.Label = strings.Repeat("x", n)
				if proto.Size(d) == budget {
					return d
				}
			}
		}
		t.Fatalf("The cut description fixture could not fill its last %d bytes.", budget-before)
	}
}

func requireCutChoice(t *testing.T, choice *webv1.HarnessChoice, id string, want *linkv1.HarnessDescription) {
	t.Helper()
	got := choice.GetDescription()
	if choice.GetId() != id || !got.GetSignedIn() || !got.GetCut() || got.GetAdapterVersion() != want.GetAdapterVersion() {
		t.Fatal("The accepted description did not retain the stable choice, signed-in result, adapter version and cut marker.")
	}
	sameOption := func(got *webv1.HarnessOption, want *linkv1.HarnessOption) bool {
		return got.GetId() == want.GetId() && got.GetLabel() == want.GetLabel()
	}
	if !slices.EqualFunc(got.GetModes(), want.GetModes(), sameOption) ||
		!slices.EqualFunc(got.GetDefaultModelEfforts(), want.GetDefaultModelEfforts(), sameOption) ||
		!slices.EqualFunc(got.GetModels(), want.GetModels(), func(got *webv1.HarnessModel, want *linkv1.HarnessModel) bool {
			return got.GetId() == want.GetId() && got.GetLabel() == want.GetLabel() &&
				slices.EqualFunc(got.GetEfforts(), want.GetEfforts(), sameOption)
		}) {
		t.Error("The accepted cut description changed the order or content of the retained options.")
	}
}
