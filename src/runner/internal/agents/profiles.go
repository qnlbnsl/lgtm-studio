package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The harness profiles of stage 2, part 7, rules 1 to 5 (docs/specs/2026-12-02-cursor-gemini-harnesses-design.md).
//
// Each harness that the runner can start has one profile, and every place that once asked whether
// a harness is Codex reads the profile instead. A harness without a profile is refused at every
// entry, and no harness falls back to Claude Code's profile. The empty name stays Claude Code's.

// harnessProfile is the one row of the runner that says everything about one harness. A field left
// at its zero value means that the harness has no such behaviour, never that it behaves as Claude
// Code does.
type harnessProfile struct {
	// name is the harness's slug on the link.
	name string
	// nativeRegistryID binds a pinned standalone ACP executable to its published registry identity.
	nativeRegistryID string
	// levelModes holds the mode of each permission level, from Read only to Full access.
	levelModes [5]string
	// allowOnceMode is the mode that the option allow-once of a request to change the mode sets, or
	// "" when that option sets no mode.
	allowOnceMode string
	// setModelMethod is the method of a change of model in the older shape of choices (rule 4). Empty
	// means session/set_model.
	setModelMethod string
	// startReport says that every turn begins with the adapter's start report.
	startReport bool
	// compactionCommand is the text of the harness's own compaction command, or "".
	compactionCommand string
	// steering says that the harness may offer steering. The adapter's initialize answer must still
	// report it.
	steering bool
	// promptRole prepends role instructions on the first turn of a new session.
	promptRole bool
	// sessionParams returns the parameters of session/new, session/resume and session/load. Nil
	// means the plain parameters: the folder and no tool server.
	sessionParams func(s *acpSession, directory string) map[string]any
	// environment returns the fixed variables that the guard adds to the launch of the harness.
	environment func(launch adapterLaunch) []string
	// searchPath says that the guard may put the folder of the pinned ripgrep first on the search
	// path of the launch.
	searchPath bool
	// signInToken says that a launch may carry the token of a sign-in (Claude Code's
	// CLAUDE_CODE_OAUTH_TOKEN).
	signInToken bool
	// sessionCredits says that the removal of credits is a setting of the session.
	sessionCredits bool
	// toolTicketInEnvironment supplies the ticket that the harness expands by reference.
	toolTicketInEnvironment bool
	// toolsMarkedByServer says that a permission request of a tool names its server. Otherwise the
	// request names a call of the turn, which the turn's output remembers with its server.
	toolsMarkedByServer bool
	// questionInTitle says that a form's question names its text in title and its header in
	// description. Otherwise the header is in title and the text in description.
	questionInTitle bool
	// usageLaunch and readAccount read the account and the limits of the harness's active sign-in.
	// Nil means that the harness reports no account.
	usageLaunch func(adapterLaunch) (adapterLaunch, bool)
	readAccount func(context.Context, *guardProcess, bool) (usageAccount, error)
	// limitsInUsageUpdates says that the session's usage_update frames carry limit readings.
	// limitsByRelay says that the harness's limit updates arrive through the relay of its launch.
	limitsInUsageUpdates, limitsByRelay bool
	// inputHoldsCacheReads says that a turn's input tokens include its cache reads. noCacheWrites
	// says that the harness reports no cache writes, which count as zero.
	inputHoldsCacheReads, noCacheWrites bool
	// noTurnUsage says that the harness has no token readings for a turn.
	noTurnUsage bool
	// resolver returns the runner's resolution of the harness's pinned parts.
	resolver func(r *Runner) func(context.Context, bool) (adapterLaunch, error)
}

// harnessProfiles holds the profile of each harness by its slug.
var harnessProfiles = map[string]*harnessProfile{
	cursorHarness:      cursorProfile,
	openCodeHarness:    openCodeProfile,
	antigravityHarness: antigravityProfile,
	claudeHarness: {
		name:              claudeHarness,
		levelModes:        [5]string{"plan", "default", "acceptEdits", "auto", "bypassPermissions"},
		allowOnceMode:     "plan",
		startReport:       true,
		compactionCommand: "/compact",
		steering:          true,
		sessionParams:     claudeSessionParams,
		environment:       claudeEnvironment,
		signInToken:       true,
		sessionCredits:    true,

		toolTicketInEnvironment: true,
		toolsMarkedByServer:     true,
		usageLaunch:             claudeUsageLaunch,
		readAccount:             readClaudeAccount,
		limitsInUsageUpdates:    true,
		resolver:                func(r *Runner) func(context.Context, bool) (adapterLaunch, error) { return r.adapter },
	},
	// The modes of the Codex adapter 2.12.1 are read-only, workspace-write, agent and
	// agent-full-access. No setting of Codex asks before every change, so Codex does not offer
	// that level (issue 272, decision of 2026-12-05): it has no mode, and a start or a change of
	// level to it is refused. The server's selection.OffersLevel and the website's menus hold
	// the same rule.
	codexHarness: {
		name:              codexHarness,
		levelModes:        [5]string{"read-only", "", "workspace-write", "agent", "agent-full-access"},
		compactionCommand: "/compact",
		steering:          true,
		sessionParams:     codexSessionParams,
		environment:       codexLaunchEnvironment,
		searchPath:        true,
		questionInTitle:   true,

		usageLaunch:          codexUsageLaunch,
		readAccount:          readCodexAccount,
		limitsByRelay:        true,
		inputHoldsCacheReads: true,
		noCacheWrites:        true,
		resolver:             func(r *Runner) func(context.Context, bool) (adapterLaunch, error) { return r.codex },
	},
}

// harnessProfileOf returns the profile of the harness, or nil for a harness without one. The empty
// name is Claude Code's.
func harnessProfileOf(name string) *harnessProfile {
	if name == "" {
		name = claudeHarness
	}
	return harnessProfiles[name]
}

// knownHarness reports whether the runner can describe and start the named harness. The empty name
// is not a harness that a command may name.
func knownHarness(name string) bool {
	return name != "" && harnessProfileOf(name) != nil
}

// KnownHarness reports whether the runner can describe and start the named harness. The link
// refuses a description of any other harness.
func KnownHarness(name string) bool {
	return knownHarness(name)
}

// HarnessDefaultMode returns the mode of the level "Automatic review" of a harness, which a
// signed-in description must offer (rule 5), or "" for a harness without a profile.
func HarnessDefaultMode(name string) string {
	return harnessDefaultMode(name)
}

// profileHarness returns the name under which the describer and the account readers know the
// harness: "" for Claude Code, and the slug of any other harness.
func profileHarness(name string) string {
	if profile := harnessProfileOf(name); profile != nil && profile.name == claudeHarness {
		return ""
	}
	return name
}

// levelMode returns the mode of the level, or "" for a level outside the five.
func (p *harnessProfile) levelMode(level linkv1.PermissionLevel) string {
	if p == nil || level < linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY || level > linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS {
		return ""
	}
	return p.levelModes[level-linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY]
}

// offeredLevels returns the levels that the harness offers, in ascending order: each level that
// names a mode. The harness description carries them, and the server and the website read them
// there, so this profile is their one source (issue 272).
func (p *harnessProfile) offeredLevels() []linkv1.PermissionLevel {
	var levels []linkv1.PermissionLevel
	for level := linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY; p != nil && level <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS; level++ {
		if p.levelMode(level) != "" {
			levels = append(levels, level)
		}
	}
	return levels
}

// modelMethod returns the method of a change of model in the older shape of choices.
func (p *harnessProfile) modelMethod() string {
	if p != nil && p.setModelMethod != "" {
		return p.setModelMethod
	}
	return acpSetModelMethod
}

// plainSessionParams are the parameters of a session of a harness whose profile names none: the
// folder, no tool server of the harness's own, and the agent's folder of attached files.
func plainSessionParams(s *acpSession, directory string) map[string]any {
	params := map[string]any{"cwd": directory, "mcpServers": []any{}}
	s.addAttachmentsDirectory(params)
	return params
}
