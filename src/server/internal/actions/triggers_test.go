package actions

import (
	"slices"
	"testing"
	"time"
)

// The trigger lines are the lines under `on:` of an action file, as the machine returns them and as
// the mock's actions-data.ts shows them.
func TestTriggersReadTheLinesUnderOn(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		lines  []string
		check  func(triggers) bool
		reason string
	}{
		{"push to master", []string{"push:", "  branches: [master]"}, func(tr triggers) bool {
			return tr.push != nil && tr.push.matches("master") && !tr.push.matches("lgtm/work") && tr.pullRequest == nil
		}, "a push filter names master only"},
		{"push ignoring master", []string{"push:", "  branches-ignore: [master]"}, func(tr triggers) bool {
			return tr.push != nil && !tr.push.matches("master") && tr.push.matches("lgtm/work")
		}, "branches-ignore leaves master out"},
		{"pull request in a list", []string{"pull_request:", "  branches:", "    - main", "    - 'release/**'"}, func(tr triggers) bool {
			return tr.pullRequest != nil && tr.pullRequest.matches("main") && tr.pullRequest.matches("release/2026/12") &&
				!tr.pullRequest.matches("feature")
		}, "a block list of branches with a double star"},
		{"schedule", []string{"schedule:", "  - cron: '0 2 * * *'"}, func(tr triggers) bool {
			return len(tr.schedules) == 1 && tr.schedules[0].matches(time.Date(2026, 12, 2, 2, 0, 0, 0, time.UTC)) &&
				!tr.schedules[0].matches(time.Date(2026, 12, 2, 2, 1, 0, 0, time.UTC))
		}, "a cron line"},
		{"scalar", []string{"push"}, func(tr triggers) bool {
			return tr.push != nil && tr.push.matches("anything")
		}, "a push without filters"},
		{"flow list", []string{"[push, pull_request, workflow_dispatch]"}, func(tr triggers) bool {
			return tr.push != nil && tr.pullRequest != nil && tr.dispatch
		}, "a flow list of events"},
		{"flow mapping", []string{"{push: {branches: [main]}, pull_request: {branches-ignore: ['release/**'], types: [opened]}}"}, func(tr triggers) bool {
			return tr.push != nil && tr.push.matches("main") && !tr.push.matches("feature") &&
				tr.pullRequest != nil && tr.pullRequest.matches("feature") && !tr.pullRequest.matches("release/2026") &&
				slices.Equal(tr.pullRequestTypes, []string{"opened"})
		}, "each event has its own filters"},
		{"inline push filter", []string{"push: {branches: [main]}"}, func(tr triggers) bool {
			return tr.push != nil && tr.push.matches("main") && !tr.push.matches("feature")
		}, "an inline mapping can filter one event"},
		{"aliased branches", []string{"push: {branches: &allowed [main]}", "pull_request: {branches: *allowed}"}, func(tr triggers) bool {
			return tr.push != nil && tr.push.matches("main") && !tr.push.matches("feature") &&
				tr.pullRequest != nil && tr.pullRequest.matches("main") && !tr.pullRequest.matches("feature")
		}, "an alias within the trigger snippet preserves the branch filter"},
		{"block events", []string{"workflow_dispatch:", "push:", "  branches: [ main, 'dev*' ] # comment"}, func(tr triggers) bool {
			return tr.dispatch && tr.push.matches("develop") && tr.push.matches("main") && !tr.push.matches("dev/x")
		}, "an empty event, then one with filters and a comment"},
		{"negation", []string{"push:", "  branches:", "    - 'release/**'", "    - '!release/old/**'"}, func(tr triggers) bool {
			return tr.push.matches("release/new") && !tr.push.matches("release/old/1")
		}, "a later negative pattern wins"},
		{"indentless filters", []string{
			"push:", "  branches-ignore:", "  - 'draft/**'",
			"pull_request:", "  branches:", "  - 'release/**'", "  - '!release/old/**'", "  - 'release/old/kept'",
			"  types:", "  - reopened", "  - synchronize", "  paths: ['src/**']",
		}, func(tr triggers) bool {
			return tr.push != nil && tr.push.matches("main") && !tr.push.matches("draft/feature") &&
				tr.pullRequest != nil && tr.pullRequest.matches("release/new") && !tr.pullRequest.matches("release/old/1") &&
				tr.pullRequest.matches("release/old/kept") && !tr.pullRequest.matches("main") &&
				slices.Equal(tr.pullRequestTypes, []string{"reopened", "synchronize"})
		}, "indentless lists preserve exclusions, pattern order, and pull request types"},
		{"nested fields", []string{
			"push: {tags: ['v*']}", "pull_request:", "  other: {branches: ['release/**'], types: [closed]}",
			"  types: [opened]", "workflow_dispatch:", "  inputs: {branches: {type: string}}",
		}, func(tr triggers) bool {
			return tr.push != nil && !tr.push.matches("main") && tr.pullRequest != nil && tr.pullRequest.matches("main") &&
				tr.dispatch && slices.Equal(tr.pullRequestTypes, []string{"opened"})
		}, "branches and types are scoped to direct event fields"},
	}
	for _, c := range cases {
		if got := parseTriggers(c.lines); !c.check(got) {
			t.Errorf("%s: the triggers %+v do not hold: %s.", c.name, got, c.reason)
		}
	}
}

func TestCronFollowsGitHubFields(t *testing.T) {
	t.Parallel()
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	cases := []struct {
		spec  string
		time  time.Time
		match bool
	}{
		{"*/15 * * * *", at(2, 5, 30), true},
		{"*/15 * * * *", at(2, 5, 31), false},
		{"0 9-17 * * 1-5", at(2, 10, 0), true},  // 2026-12-02 is a Wednesday.
		{"0 9-17 * * 1-5", at(5, 10, 0), false}, // a Saturday.
		{"30 4 1,15 * *", at(15, 4, 30), true},
		// Day of the month and day of the week both set: either matches.
		{"0 0 1 * 3", at(2, 0, 0), true},
		{"0 0 1 * SUN", at(6, 0, 0), true},
	}
	for _, c := range cases {
		spec, ok := parseCron(c.spec)
		if !ok {
			t.Errorf("The cron %q was refused.", c.spec)
			continue
		}
		if got := spec.matches(c.time); got != c.match {
			t.Errorf("The cron %q at %s matched %v, want %v.", c.spec, c.time, got, c.match)
		}
	}
	for _, bad := range []string{"", "* * * *", "61 * * * *", "* * * * * *", "a b c d e"} {
		if _, ok := parseCron(bad); ok {
			t.Errorf("The cron %q was accepted.", bad)
		}
	}
}

func TestActionPathsStayInTheWorkflowsFolder(t *testing.T) {
	t.Parallel()
	for _, good := range []string{".github/workflows/check.yml", ".github/workflows/full run.yaml"} {
		if !validActionPath(good) {
			t.Errorf("The path %q was refused.", good)
		}
	}
	for _, bad := range []string{"", "check.yml", ".github/workflows/../secret.yml", ".github/workflows/sub/x.yml",
		".github/workflows/x.txt", "/.github/workflows/x.yml", ".github/workflows/.yml"} {
		if validActionPath(bad) {
			t.Errorf("The path %q was accepted.", bad)
		}
	}
}
