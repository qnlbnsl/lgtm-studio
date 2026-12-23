package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	acpDescriptionID    = "018f0bab-b00f-7a1c-8abc-000000000011"
	acpDescriptionLimit = 32768
	acpEventLimit       = 49152
)

func TestSprint5Description(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	t.Run("ordered_screened_choices", func(t *testing.T) {
		t.Parallel()
		longLabel := strings.Repeat("x", 124) + acpFixturePrivate + "éé"
		screened := strings.Repeat("x", 124) + "*é"
		unsafe := "opaque-" + acpFixturePrivate
		overlong := strings.Repeat("é", 65)
		modes := acpSelect("mode", "mode", "default", acpChoice("default", "Ask"),
			acpChoice("unknown", "Unknown"), acpChoice("auto", longLabel), acpChoice("auto", "Duplicate mode"),
			acpChoice("plan", "Read only"))
		models := acpSelect("model", "model", "local", acpChoice("remote", "Remote first"),
			acpChoice(unsafe, "Unsafe identifier"), acpChoice("local", "Local"),
			acpChoice("remote", "Duplicate model"), acpChoice(overlong, "Overlong identifier"),
			acpChoice("", "Empty identifier"), acpChoice("third", "Third"))
		local := acpSelect("effort", "thought_level", "medium", acpChoice("medium", "Medium first"),
			acpChoice("medium", "Duplicate effort"), acpChoice(unsafe, "Unsafe identifier"),
			acpChoice("low", "Low"), acpChoice(overlong, "Overlong identifier"), acpChoice("", "Empty identifier"))
		remote := acpSelect("effort", "thought_level", "high", acpChoice("high", longLabel))
		script := describeACPChoices(longLabel, true, modes, models, local).
			config("model", "remote", []acpFields{modes, describeCurrent(models, "remote"), remote}).
			config("model", "third", []acpFields{modes, describeCurrent(models, "third")})
		f := build.describe(t, script, descriptionFixtureFilter(), longLabel)
		report, err := f.run()

		want := &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: screened, SignedIn: true,
			Modes:               []*linkv1.HarnessOption{descriptionOption("default", "Ask"), descriptionOption("auto", screened), descriptionOption("plan", "Read only")},
			DefaultModelEfforts: []*linkv1.HarnessOption{descriptionOption("medium", "Medium first"), descriptionOption("low", "Low")},
			Models: []*linkv1.HarnessModel{
				{Id: "local", Label: "Local", Efforts: []*linkv1.HarnessOption{descriptionOption("medium", "Medium first"), descriptionOption("low", "Low")}},
				{Id: "remote", Label: "Remote first", Efforts: []*linkv1.HarnessOption{descriptionOption("high", screened)}},
				{Id: "third", Label: "Third"},
			},
		}
		requireDescription(t, report, err, want)
		f.requireProbe(t, "session/set_config_option", "session/set_config_option")
	})

	t.Run("refused_model_is_left_out", func(t *testing.T) {
		t.Parallel()
		// A Claude Code account may be refused one model, for example with a rate limit, and the adapter
		// answers its change with an internal error. The other models are still described.
		modes := acpSelect("mode", "mode", "auto", acpChoice("auto", "Auto"))
		models := acpSelect("model", "model", "local", acpChoice("local", "Local"),
			acpChoice("limited", "Limited"), acpChoice("third", "Third"))
		script := describeACPChoices("fixture", true, modes, models).
			expect("session/set_config_option", acpSelection("model", "limited")).failure(-32603).
			config("model", "third", []acpFields{modes, describeCurrent(models, "third")})
		f := build.describe(t, script, descriptionFixtureFilter(), "fixture")
		report, err := f.run()
		want := &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", SignedIn: true,
			Modes:  []*linkv1.HarnessOption{descriptionOption("auto", "Auto")},
			Models: []*linkv1.HarnessModel{{Id: "local", Label: "Local"}, {Id: "third", Label: "Third"}},
		}
		requireDescription(t, report, err, want)
	})

	t.Run("exact_inner_budget", func(t *testing.T) {
		t.Parallel()
		const firstModelEfforts, secondModelEfforts = 70, 53
		longOptions := func(prefix string, count int) []*linkv1.HarnessOption {
			result := make([]*linkv1.HarnessOption, 0, count)
			for i := range count {
				id := fmt.Sprintf("%s%03d%s", prefix, i, strings.Repeat("k", 124))
				result = append(result, descriptionOption(id, strings.Repeat("L", 128)))
			}
			return result
		}
		medium := descriptionOption("medium", "Medium")
		first := longOptions("a", firstModelEfforts)
		second := longOptions("b", secondModelEfforts)
		// The levels of Claude Code take 7 bytes of the budget.
		second = append(second, descriptionOption("edge", strings.Repeat("L", 44)))
		want := &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", SignedIn: true, Cut: true,
			Modes:               []*linkv1.HarnessOption{descriptionOption("auto", "Auto")},
			DefaultModelEfforts: []*linkv1.HarnessOption{medium},
			Models: []*linkv1.HarnessModel{
				{Id: "local", Label: "Local", Efforts: []*linkv1.HarnessOption{medium}},
				{Id: "alpha", Label: "Alpha", Efforts: first},
				{Id: "beta", Label: "Beta", Efforts: second},
			},
		}
		if proto.Size(want) != acpDescriptionLimit {
			t.Fatal("the fixture did not put the last fitting effort at the exact inner budget")
		}
		// The next model effort and the remaining model exceed the exact budget.
		secondOffered := append(append([]*linkv1.HarnessOption{}, second...),
			descriptionOption("omit", "Omit"), descriptionOption("tail", "Tail"))
		modes := acpSelect("mode", "mode", "auto", acpChoice("auto", "Auto"))
		models := acpSelect("model", "model", "local", acpChoice("alpha", "Alpha"), acpChoice("local", "Local"),
			acpChoice("beta", "Beta"), acpChoice("gamma", "Gamma"))
		configFor := func(model string, efforts []*linkv1.HarnessOption) []acpFields {
			choices := make([]acpFields, 0, len(efforts))
			for _, effort := range efforts {
				choices = append(choices, acpChoice(effort.Id, effort.Label))
			}
			return []acpFields{modes, describeCurrent(models, model),
				acpSelect("effort", "thought_level", efforts[0].Id, choices...)}
		}
		script := describeACPChoices("fixture", true, configFor("local", []*linkv1.HarnessOption{medium})...).
			config("model", "alpha", configFor("alpha", first)).
			config("model", "beta", configFor("beta", secondOffered)).
			config("model", "gamma", []acpFields{modes, describeCurrent(models, "gamma")})
		f := build.describe(t, script, descriptionFixtureFilter(), "fixture")
		report, err := f.run()
		requireDescription(t, report, err, want)
		if proto.Size(report.GetDescription()) != acpDescriptionLimit {
			t.Error("the encoded description did not fill the inner limit including its cut marker")
		}
		event := &linkv1.Event{
			Number: 1, HappenedAt: timestamppb.New(time.Unix(1700000000, 0)),
			Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: report},
		}
		if proto.Size(report) <= acpDescriptionLimit || proto.Size(event) <= acpDescriptionLimit ||
			proto.Size(event) > acpEventLimit {
			t.Error("the numbered wrapper did not fit the independent event limit")
		}
		// Beta's efforts were cut, so the description ends there and gamma is not probed (issue 1780).
		f.requireProbe(t, "session/set_config_option", "session/set_config_option")
	})

	t.Run("cut_in_middle_group_ends_the_prefix", func(t *testing.T) {
		t.Parallel()
		// The default model's efforts do not all fit. The description is one prefix, so the default
		// model and the remaining models are left out, and no model is probed (issue 1780).
		efforts := make([]*linkv1.HarnessOption, 0, 140)
		for i := range cap(efforts) {
			efforts = append(efforts, descriptionOption(fmt.Sprintf("e%03d%s", i, strings.Repeat("k", 124)), strings.Repeat("L", 128)))
		}
		const retained = 123
		want := &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", SignedIn: true, Cut: true,
			Modes:               []*linkv1.HarnessOption{descriptionOption("auto", "Auto")},
			DefaultModelEfforts: efforts[:retained],
		}
		next := proto.CloneOf(want)
		next.DefaultModelEfforts = efforts[:retained+1]
		if proto.Size(want) > acpDescriptionLimit || proto.Size(next) <= acpDescriptionLimit {
			t.Fatal("the expected effort prefix did not stop at the description budget")
		}
		choices := make([]acpFields, 0, len(efforts))
		for _, effort := range efforts {
			choices = append(choices, acpChoice(effort.Id, effort.Label))
		}
		modes := acpSelect("mode", "mode", "auto", acpChoice("auto", "Auto"))
		models := acpSelect("model", "model", "local", acpChoice("local", "Local"), acpChoice("small", "Small"))
		script := describeACPChoices("fixture", true, modes, models,
			acpSelect("effort", "thought_level", efforts[0].Id, choices...)).
			config("model", "small", []acpFields{modes, describeCurrent(models, "small")})
		f := build.describe(t, script, nil, "fixture")
		report, err := f.run()
		requireDescription(t, report, err, want)
		f.requireProbe(t)
	})

	t.Run("large_session_new_reply", func(t *testing.T) {
		t.Parallel()
		const retainedAlternatives = 123
		choices, alternatives := largeDescriptionModels(200)
		defaultModel := &linkv1.HarnessModel{Id: "local", Label: "Local", Efforts: []*linkv1.HarnessOption{
			descriptionOption("medium", "Medium"), descriptionOption("low", "Low"),
		}}
		want := &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", SignedIn: true, Cut: true,
			Modes:               []*linkv1.HarnessOption{descriptionOption("auto", "Auto"), descriptionOption("plan", "Plan")},
			DefaultModelEfforts: defaultModel.Efforts,
			Models:              append([]*linkv1.HarnessModel{defaultModel}, alternatives[:retainedAlternatives]...),
		}
		next := proto.CloneOf(want)
		next.Models = append(next.Models, alternatives[retainedAlternatives])
		if proto.Size(want) > acpDescriptionLimit || proto.Size(next) <= acpDescriptionLimit {
			t.Fatal("the expected model prefix did not stop at the description budget")
		}

		modelChoices := append([]acpFields{choices[0], acpChoice(defaultModel.Id, defaultModel.Label)}, choices[1:]...)
		script := describeACPChoices("fixture", true,
			acpSelect("mode", "mode", "auto", acpChoice("auto", "Auto"),
				acpChoice("unknown", "Unknown"), acpChoice("plan", "Plan")),
			acpSelect("model", "model", defaultModel.Id, modelChoices...),
			acpSelect("effort", "thought_level", "medium", acpChoice("medium", "Medium"), acpChoice("low", "Low")))
		frame := script[len(script)-1].Frame
		frame["id"] = 2
		encoded, err := json.Marshal(frame)
		delete(frame, "id")
		if err != nil || len(encoded)+1 != 56_387 {
			t.Fatal("the session creation fixture did not produce the expected reply size")
		}
		var probes []string
		for i, model := range alternatives {
			// Keep each later reply small. It only needs to offer the selected model and the next one.
			offered := choices[i:min(i+2, len(choices))]
			script = script.config("model", model.Id, []acpFields{acpSelect("model", "model", model.Id, offered...)})
			if i < retainedAlternatives {
				// A model that does not fit ends the description before it is probed (issue 1780).
				probes = append(probes, "session/set_config_option")
			}
		}
		f := build.describe(t, script, nil, "fixture")
		report, err := f.run()
		requireDescriptionIdentity(t, report, err)
		if report.GetDescription() == nil {
			t.Fatalf("the large session reply produced failure %s instead of a usable description", report.GetFailure())
		}
		requireDescription(t, report, err, want)
		f.requireProbe(t, probes...)
	})

	t.Run("usable_without_optional_lists", func(t *testing.T) {
		t.Parallel()
		modes := acpSelect("mode", "mode", "auto", acpChoice("auto", "Auto"))
		f := build.describe(t, describeACPChoices("fixture", true, modes), nil, "fixture")
		report, err := f.run()
		requireDescription(t, report, err, &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", SignedIn: true, Modes: []*linkv1.HarnessOption{descriptionOption("auto", "Auto")},
		})
		f.requireProbe(t)
	})

	t.Run("signed_out_with_choices", func(t *testing.T) {
		t.Parallel()
		modes := acpSelect("mode", "mode", "plan", acpChoice("plan", "Read only"))
		f := build.describe(t, describeACPChoices("fixture", false, modes), nil, "fixture")
		report, err := f.run()
		requireDescription(t, report, err, &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", Modes: []*linkv1.HarnessOption{descriptionOption("plan", "Read only")},
		})
		f.requireProbe(t)
	})

	for _, tc := range []struct {
		name   string
		script acpScript
		reason linkv1.HarnessDescriptionFailure
	}{
		{"signed_out_without_choices", acpScript{}.initialize().expect("session/new", nil).failure(-32000),
			linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT},
		{"signed_in_without_auto", describeACPChoices("fixture", true, acpSelect("mode", "mode", "plan", acpChoice("plan", "Read only"))),
			linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER},
		{"failed_setup", acpScript{}.initialize().expect("session/new", nil).failure(-32603),
			linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := build.describe(t, tc.script, nil, "fixture")
			report, err := f.run()
			requireDescriptionFailure(t, report, err, tc.reason)
			f.requireProbe(t)
		})
	}

	t.Run("missing_adapter", func(t *testing.T) {
		t.Parallel()
		f := build.describe(t, nil, nil, "fixture")
		f.describer.resolve = func(_ context.Context, install bool) (adapterLaunch, error) {
			f.install = install
			return adapterLaunch{}, errGuardAdapter
		}
		report, err := f.run()
		requireDescriptionFailure(t, report, err, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING)
		if !f.install || f.guard != nil {
			t.Error("a missing adapter did not use the description-only resolution path")
		}
	})
}

func describeACPChoices(version string, signedIn bool, config ...acpFields) acpScript {
	state := "unauthenticated"
	if signedIn {
		state = "authenticated"
	}
	return acpScript{}.initializeVersion(version).expect("session/new", nil).
		frame(acpFields{"method": "auth/status_update", "params": acpFields{"state": state}}).
		reply(acpFields{"sessionId": acpFixtureSession, "configOptions": config})
}

func describeCurrent(config acpFields, value string) acpFields {
	result := make(acpFields, len(config))
	for key, field := range config {
		result[key] = field
	}
	result["currentValue"] = value
	return result
}

func descriptionOption(id, label string) *linkv1.HarnessOption {
	return &linkv1.HarnessOption{Id: id, Label: label}
}

func largeDescriptionModels(count int) ([]acpFields, []*linkv1.HarnessModel) {
	choices := make([]acpFields, 0, count)
	models := make([]*linkv1.HarnessModel, 0, count)
	label := strings.Repeat("L", 128)
	for i := range count {
		id := fmt.Sprintf("%04d%s", i, strings.Repeat("m", 124))
		choices = append(choices, acpChoice(id, label))
		models = append(models, &linkv1.HarnessModel{Id: id, Label: label})
	}
	return choices, models
}

func descriptionFixtureFilter() *OutputFilter {
	return &OutputFilter{
		NewText: func() TextStream { return &outputMaskStream{} },
		SafeKey: func(value string) bool { return !strings.Contains(value, acpFixturePrivate) },
		Display: func(value string, capBytes int) string {
			value = strings.ReplaceAll(value, acpFixturePrivate, "*")
			if len(value) <= capBytes {
				return value
			}
			for capBytes > 0 && !utf8.RuneStart(value[capBytes]) {
				capBytes--
			}
			return value[:capBytes]
		},
	}
}

type acpDescriptionFixture struct {
	describer   describer
	ctx         context.Context
	install     bool
	setDeadline time.Time
	guard       *guardProcess
	wire        *acpFixtureWire
}

func (b acpFixtureBuild) describe(t *testing.T, script acpScript, filter *OutputFilter, version string) *acpDescriptionFixture {
	t.Helper()
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	f := &acpDescriptionFixture{ctx: ctx}
	f.describer = describer{stateDir: root, helper: b.helper, env: []string{"HOME=" + root}, filter: fixtureFilter()}
	if filter != nil {
		f.describer.filter = *filter
	}
	// The fixture never exits by itself, so the return must follow the guard's
	// exit proof even when setup failed or the description was cut.
	launch := b.launch(t, root, "describe.json", version, slices.Clip(script).wait("never-release-description"))
	f.describer.resolve = func(_ context.Context, install bool) (adapterLaunch, error) {
		f.install = install
		return launch, nil
	}
	f.describer.start = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		f.setDeadline, _ = ctx.Deadline()
		p, err := startGuard(ctx, spec)
		if p != nil {
			f.guard, f.wire = p, watchACPWire(p)
			t.Cleanup(func() { stopACPFixture(t, p) })
		}
		return p, err
	}
	return f
}

func (f *acpDescriptionFixture) run() (*linkv1.HarnessDescribed, error) {
	return f.describer.Describe(f.ctx, acpDescriptionID, &linkv1.DescribeHarness{Harness: "claude"})
}

func (f *acpDescriptionFixture) requireProbe(t *testing.T, configs ...string) {
	t.Helper()
	if !f.install || f.guard == nil || f.wire == nil {
		t.Fatal("the description did not resolve the adapter and open a disposable guarded session")
	}
	select {
	case <-f.guard.done:
		if f.guard.result != nil {
			t.Error("the disposable session returned without a verified group exit")
		}
	default:
		t.Error("the description returned while its disposable group was still live")
	}
	deadline, _ := f.ctx.Deadline()
	if f.setDeadline.IsZero() || f.setDeadline.After(deadline) {
		t.Error("the description did not carry a setup deadline bounded by its command")
	}
	requireACPMethods(t, f.wire, append([]string{"initialize", "session/new"}, configs...)...)
	requireACPHandshake(t, f.wire, "")
	f.wire.requireNoGoal(t)
}

// describedLevels are the permission levels that the profile of Claude Code offers: all five.
var describedLevels = []linkv1.PermissionLevel{1, 2, 3, 4, 5}

func requireDescription(t *testing.T, report *linkv1.HarnessDescribed, err error, want *linkv1.HarnessDescription) {
	t.Helper()
	requireDescriptionIdentity(t, report, err)
	if !proto.Equal(report.GetDescription(), want) {
		t.Fatal("the description did not contain the exact screened and ordered choice prefix")
	}
}

func requireDescriptionFailure(t *testing.T, report *linkv1.HarnessDescribed, err error, want linkv1.HarnessDescriptionFailure) {
	t.Helper()
	requireDescriptionIdentity(t, report, err)
	if report.GetDescription() != nil || report.GetFailure() != want {
		t.Fatalf("the description did not return the fixed failure %s", want)
	}
}

func requireDescriptionIdentity(t *testing.T, report *linkv1.HarnessDescribed, err error) {
	t.Helper()
	if err != nil || report.GetCommandId() != acpDescriptionID || report.GetHarness() != "claude" {
		t.Fatal("the description did not return a result for the exact command and harness")
	}
}
