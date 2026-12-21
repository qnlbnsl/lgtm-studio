package runner

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// TestSessionSetupWrongForms covers two of the three wrong forms of session setup in issue 1782.
// The third, an oversized reply or an unknown notification, belongs to issues 1778 and 1744.
func TestSessionSetupWrongForms(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)

	// The effort reply resets the mode, so setup sends the mode once more. That last reply resets
	// the effort. Setup must check the effort after it, and refuse the choice.
	t.Run("last_mode_reply_resets_the_effort", func(t *testing.T) {
		t.Parallel()
		script := acpScript{}.open(acpFixtureConfig("default", "local", "medium")).
			config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
			config("effort", "low", acpFixtureConfig("default", "local", "low")).
			config("mode", "auto", acpFixtureConfig("auto", "local", "medium"))
		f := build.start(t, script)
		start := f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW)
		start.EffortId = proto.String("low")
		session, err := openSession(f.ctx, f.guard, f.dir)
		requireACPSession(t, session, err)
		_, err = session.configure(f.ctx, start)
		requireACPReason(t, err, linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED)
		f.requireNoGoal(t)
	})

	// The other description cases have a command shorter than the default startup limit, so
	// the command bounds their setup. Here the command is longer, and the startup limit alone
	// must bound the setup.
	t.Run("description_setup_ends_at_the_startup_limit", func(t *testing.T) {
		t.Parallel()
		const limit = 15 * time.Second
		modes := acpSelect("mode", "mode", "plan", acpChoice("plan", "Read only"))
		f := build.describe(t, describeACPChoices("fixture", false, modes), nil, "fixture")
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		f.ctx = ctx
		f.describer.startupLimit = limit
		before := time.Now()
		report, err := f.run()
		after := time.Now()
		requireDescription(t, report, err, &linkv1.HarnessDescription{
			Levels:         describedLevels,
			AdapterVersion: "fixture", Modes: []*linkv1.HarnessOption{descriptionOption("plan", "Read only")},
		})
		if f.setDeadline.Before(before.Add(limit)) || f.setDeadline.After(after.Add(limit)) {
			t.Errorf("the setup deadline was %s after the call, want the startup limit of %s", f.setDeadline.Sub(before), limit)
		}
		f.requireProbe(t)
	})
}
