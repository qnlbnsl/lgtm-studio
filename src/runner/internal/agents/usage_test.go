package agents

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	usageFixtureEmail = "Owner@Example.test"
	usageFixtureReset = "2026-12-02T15:00:00Z"
)

// The account key is made once, belongs to the owner only, and gives every reader the same
// identifier for the same harness and subject.
func TestUsageAccountIdentifier(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	key, err := loadUsageKey(root)
	if err != nil || len(key) != usageKeySize {
		t.Fatalf("The key could not be made: %v.", err)
	}
	info, err := os.Lstat(filepath.Join(root, usageKeyFile))
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatal("The key file is not private to its owner.")
	}
	again, err := loadUsageKey(root)
	if err != nil || string(again) != string(key) {
		t.Fatal("A second read did not return the same key.")
	}
	id := usageAccountID(key, "claude", "subject")
	if !validUsageAccountID(id) || usageAccountID(again, "", "subject") != id {
		t.Fatalf("The identifier %q is not stable 64-character hexadecimal.", id)
	}
	if usageAccountID(key, "codex", "subject") == id || usageAccountID(key, "claude", "other") == id {
		t.Fatal("Another harness or subject derived the same identifier.")
	}
	if err := os.Chmod(filepath.Join(root, usageKeyFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadUsageKey(root); err == nil {
		t.Fatal("A key that others can read was used.")
	}
}

// A signed-in Claude Code description reads the account and the plan windows from the pinned
// companion. Only the opaque identifier and the allowlisted windows leave the machine.
func TestClaudeDescriptionReadsAccountUsage(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	script := describeACPChoices("fixture", true, acpSelect("mode", "mode", "auto", acpChoice("auto", "Auto")))

	f := build.describe(t, script, descriptionFixtureFilter(), "fixture")
	root := f.describer.stateDir
	launch, _ := f.describer.resolve(f.ctx, true)
	addUsageCompanion(t, &launch, root, claudeCompanionLines(usageFixtureEmail)...)
	f.describer.resolve = func(context.Context, bool) (adapterLaunch, error) { return launch, nil }
	starts := 0
	start := f.describer.start
	f.describer.start = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		starts++
		if starts == 1 {
			return start(ctx, spec)
		}
		return startGuard(ctx, spec)
	}
	report, err := f.run()
	description := report.GetDescription()
	if err != nil || description == nil || !description.GetSignedIn() {
		t.Fatalf("The description failed: %v, %v.", report, err)
	}
	key, err := loadUsageKey(root)
	if err != nil {
		t.Fatal(err)
	}
	want := usageAccountID(key, "claude", "email\x00owner@example.test\x00organization\x00Fixture "+acpFixturePrivate)
	if description.GetAccountId() != want {
		t.Fatalf("The account was %q, want the hash of the address and organization.", description.GetAccountId())
	}
	usage := description.GetAccountUsage()
	if usage.GetAccountId() != want || usage.GetHarness() != "claude" || !usage.GetComplete() || !usage.GetObservedAt().IsValid() {
		t.Fatalf("The first reading %v does not match the description.", usage)
	}
	reset, _ := time.Parse(time.RFC3339, usageFixtureReset)
	limits := usage.GetLimits()
	if len(limits) != 2 ||
		limits[0].GetKey() != "five_hour" || limits[0].GetUsedBasisPoints() != 2350 || limits[0].GetWindowMinutes() != 300 ||
		!limits[0].GetResetsAt().AsTime().Equal(reset) || limits[0].ModelId != nil ||
		limits[1].GetKey() != "seven_day_opus" || limits[1].GetUsedBasisPoints() != 10000 || limits[1].GetModelId() != "opus" {
		t.Fatalf("The windows were %v, want five_hour and seven_day_opus only.", limits)
	}
	wire, _ := proto.Marshal(report)
	for _, private := range []string{"example.test", "Example.test", acpFixturePrivate, "Fixture"} {
		if strings.Contains(string(wire), private) {
			t.Fatalf("The report carried the account's own text %q.", private)
		}
	}

	// Missing identity must leave a previous binding intact.
	describeWith := func(t *testing.T, lines ...string) *linkv1.HarnessDescription {
		t.Helper()
		f := build.describe(t, script, nil, "fixture")
		launch, _ := f.describer.resolve(f.ctx, true)
		addUsageCompanion(t, &launch, f.describer.stateDir, lines...)
		f.describer.resolve = func(context.Context, bool) (adapterLaunch, error) { return launch, nil }
		first := true
		start := f.describer.start
		f.describer.start = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
			if first {
				first = false
				return start(ctx, spec)
			}
			return startGuard(ctx, spec)
		}
		report, err := f.run()
		if err != nil || report.GetDescription() == nil || !report.GetDescription().GetSignedIn() {
			t.Fatalf("The description failed: %v, %v.", report, err)
		}
		return report.GetDescription()
	}
	t.Run("without_an_address", func(t *testing.T) {
		t.Parallel()
		description := describeWith(t, claudeCompanionLines("")...)
		if description.AccountId != nil || description.GetAccountUsage() != nil {
			t.Fatalf("A sign-in without an address was not reported as an unknown identity: %v.", description)
		}
	})
	t.Run("without_windows", func(t *testing.T) {
		t.Parallel()
		// An answer without a window keeps the identity and is not a reading, which would erase the
		// windows that the server holds.
		for name, limits := range map[string]string{
			"null": `null`, "null windows": `{"five_hour":null,"seven_day":null}`, "unknown window": `{"other":{"utilization":5}}`,
		} {
			lines := claudeCompanionLines(usageFixtureEmail)
			lines[2] = `{"type":"control_response","response":{"subtype":"success","request_id":"lgtm-usage-2",` +
				`"response":{"rate_limits_available":true,"rate_limits":` + limits + `}}}`
			description := describeWith(t, lines...)
			if description.AccountId == nil || description.GetAccountUsage() != nil {
				t.Errorf("%s: the description was %v, want the account without a reading.", name, description)
			}
		}
	})
	t.Run("failed_read", func(t *testing.T) {
		t.Parallel()
		description := describeWith(t, `{"type":"system","subtype":"init"}`,
			`{"type":"control_response","response":{"subtype":"error","request_id":"lgtm-usage-1","error":"unsupported"}}`)
		if description.AccountId != nil || description.GetAccountUsage() != nil {
			t.Fatalf("A failed account read was reported as an identity: %v.", description)
		}
	})
}

// A start that the server bound to an account checks it before launch: the same account goes on,
// another fails with account changed, and a resume or an unbound start is
// not checked. The runner's agent supervisor rereads the limits once after an unexplained exhaustion.
func TestStartChecksBoundAccount(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root := claimTestRoot(t)
	launch := adapterLaunch{Program: build.agent, Args: []string{"unused"}, Members: map[string][32]byte{build.agent: build.digest}}
	addUsageCompanion(t, &launch, root, claudeCompanionLines(usageFixtureEmail)...)
	var mu sync.Mutex
	var emitted []*linkv1.Event
	r, err := New(t.Context(), Options{
		StateDir: root, Limit: 1, RunID: "usage-run", HelperExecutable: build.helper, Env: []string{"HOME=" + root},
		Filter: fixtureFilter(),
		Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil },
		Emit: func(_ context.Context, event *linkv1.Event) (uint64, error) {
			mu.Lock()
			defer mu.Unlock()
			emitted = append(emitted, proto.CloneOf(event))
			return uint64(len(emitted)), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = r.Shutdown(ctx)
	})
	key, err := loadUsageKey(root)
	if err != nil {
		t.Fatal(err)
	}
	bound := usageAccountID(key, "claude", "email\x00owner@example.test\x00organization\x00Fixture "+acpFixturePrivate)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	l := &lead{id: "usage-start"}
	for _, tc := range []struct {
		name    string
		request *linkv1.StartAgent
		want    linkv1.AgentReportReason
	}{
		{"same", &linkv1.StartAgent{Harness: "claude", AccountId: proto.String(bound)}, startPrepared},
		{"other", &linkv1.StartAgent{Harness: "claude", AccountId: proto.String(strings.Repeat("0", 64))},
			linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED},
		{"resume", &linkv1.StartAgent{Harness: "claude", AccountId: proto.String(strings.Repeat("0", 64)),
			ResumeSessionId: proto.String("saved")}, startPrepared},
		{"unbound", &linkv1.StartAgent{Harness: "claude"}, startPrepared},
	} {
		if got := r.checkStartAccount(ctx, l, tc.request); got != tc.want {
			t.Errorf("%s: the check gave %v, want %v.", tc.name, got, tc.want)
		}
	}

	// A companion without an address cannot verify the binding.
	unverified := launch
	unverified.Members = map[string][32]byte{build.agent: build.digest}
	addUsageCompanion(t, &unverified, claimTestRoot(t), claudeCompanionLines("")...)
	r.opts.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return unverified, nil }
	reads := 0
	startGuard := r.opts.StartGuard
	r.opts.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		reads++
		return startGuard(ctx, spec)
	}
	request := &linkv1.StartAgent{Harness: "claude", AccountId: proto.String(bound)}
	if got := r.checkStartAccount(ctx, l, request); got != reasonOther || reads != 2 || !strings.Contains(l.preparationRefusal, "unreadable") {
		t.Errorf("After %d reads an empty identity gave %v, %q.", reads, got, l.preparationRefusal)
	}
	reads = 0
	r.opts.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
		reads++
		if reads == 2 {
			spec.Launch, _ = usageLaunchFor("claude", launch)
		}
		return startGuard(ctx, spec)
	}
	if got := r.checkStartAccount(ctx, l, request); got != startPrepared || reads != 2 {
		t.Errorf("A second read returned the bound account after %d reads, got %v", reads, got)
	}
	r.opts.StartGuard = startGuard
	r.opts.Launch = func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return launch, nil }

	// A live rejection with a reset ahead explains an exhaustion, and no reread follows.
	r.usage.bind(l.id, "claude", bound)
	ended := &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		StartId: l.id, Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT,
	}}}
	sink := r.limitSink("claude", bound)
	sink(&linkv1.AccountLimitReading{Key: "five_hour", Signal: linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED,
		ResetsAt: usageUnixTime(float64(time.Now().Add(time.Hour).Unix()))})
	live := waitUsageEvent(t, &mu, &emitted, 1)
	if live.GetComplete() || live.GetAccountId() != bound || len(live.GetLimits()) != 1 {
		t.Fatalf("The live event became %v, want one sparse window of the bound account.", live)
	}
	// The report is recorded after the emitter numbered it.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		r.usage.mu.Lock()
		recorded := !r.usage.rejectedUntil[usageBinding{"claude", bound}].IsZero()
		r.usage.mu.Unlock()
		if recorded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("The live rejection was not recorded.")
		}
	}
	if _, err := r.opts.Emit(ctx, ended); err != nil {
		t.Fatal(err)
	}
	// Without that rejection, the exhaustion asks for one complete reread.
	r.usage.mu.Lock()
	r.usage.rejectedUntil = nil
	r.usage.mu.Unlock()
	if _, err := r.opts.Emit(ctx, ended); err != nil {
		t.Fatal(err)
	}
	reread := waitUsageEvent(t, &mu, &emitted, 2)
	if !reread.GetComplete() || reread.GetAccountId() != bound || len(reread.GetLimits()) != 2 {
		t.Fatalf("The reread became %v, want the complete reading of the bound account.", reread)
	}
	// Shutting down waits for every read, so a reread of the explained exhaustion would show here.
	shutdown, stop := context.WithTimeout(context.Background(), 20*time.Second)
	defer stop()
	if err := r.Shutdown(shutdown); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	count := 0
	for _, event := range emitted {
		if event.GetAccountUsageObserved() != nil {
			count++
		}
	}
	mu.Unlock()
	if count != 2 {
		t.Fatalf("%d readings were reported, want the live one and one reread.", count)
	}
}

// The Codex probe initializes the app-server, reads the account and then its limits. It prefers
// the buckets by limit, keeps both slots of each, rejects the used-up window of a reached bucket,
// keeps a bucket's model, and drops a bucket that is not machine-readable. Without a verified
// account the identity is unknown.
func TestCodexUsageRead(t *testing.T) {
	t.Parallel()
	limits := `{"ordinaryUsageAllowed":false,` +
		`"rateLimits":{"limitId":"single","primary":{"usedPercent":1,"windowDurationMins":300,"resetsAt":null}},` +
		`"rateLimitsByLimitId":{` +
		`"codex":{"limitId":"codex","primary":{"usedPercent":40,"windowDurationMins":300,"resetsAt":1900000000},` +
		`"secondary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1900500000},"rateLimitReachedType":"rate_limit_reached"},` +
		`"codex_other":{"normalModelSlug":"gpt-fixture","primary":{"usedPercent":5,"windowDurationMins":null,"resetsAt":null}},` +
		`"Bad Bucket":{"primary":{"usedPercent":5,"windowDurationMins":5,"resetsAt":null}}},` +
		`"accountId":"account-fixture"}`
	account, methods := runCodexProbe(t, limits)
	if !slices.Equal(methods, []string{"initialize", "initialized", "account/read", "account/rateLimits/read"}) {
		t.Fatalf("The probe called %q.", methods)
	}
	if account.subject != "account\x00account-fixture" || !account.read || account.ordinary == nil || *account.ordinary {
		t.Fatalf("The account was %+v.", account)
	}
	got := account.limits
	if len(got) != 3 ||
		got[0].GetKey() != "codex.primary" || got[0].GetUsedBasisPoints() != 4000 || got[0].GetWindowMinutes() != 300 ||
		got[0].GetSignal() != linkv1.LimitSignal_LIMIT_SIGNAL_UNSPECIFIED || got[0].GetResetsAt().GetSeconds() != 1900000000 ||
		got[1].GetKey() != "codex.secondary" || got[1].GetSignal() != linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED ||
		got[2].GetKey() != "codex_other.primary" || got[2].GetModelId() != "gpt-fixture" ||
		got[2].WindowMinutes != nil || got[2].ResetsAt != nil {
		t.Fatalf("The windows were %v.", got)
	}

	// A model that the filter refuses drops its window from the report.
	secret := strings.Replace(limits, "gpt-fixture", "gpt-"+acpFixturePrivate, 1)
	account, _ = runCodexProbe(t, secret)
	observed := usageObservation("codex", strings.Repeat("a", 64), true, account.limits, account.ordinary, time.Now(),
		descriptionFixtureFilter().SafeKey)
	if len(observed.GetLimits()) != 2 || observed.GetOrdinaryUsageAllowed() {
		t.Fatalf("The screened reading was %v.", observed)
	}

	// Without the map, the single bucket is read.
	account, _ = runCodexProbe(t, `{"ordinaryUsageAllowed":null,"rateLimits":{"limitId":"codex",`+
		`"primary":{"usedPercent":12,"windowDurationMins":300,"resetsAt":null}},"accountId":"account-fixture"}`)
	if len(account.limits) != 1 || account.limits[0].GetKey() != "codex.primary" || account.ordinary != nil {
		t.Fatalf("The single bucket became %+v.", account)
	}

	// A snapshot without a verified account leaves the identity unknown. The read itself
	// succeeded, so the description ends the slot's earlier binding (finding M1 of review
	// s1-conform-account-usage).
	account, _ = runCodexProbe(t, `{"rateLimits":{"limitId":"codex"},"accountId":null}`)
	if account.subject != "" || account.read || !account.known {
		t.Fatalf("An unverified snapshot was kept: %+v.", account)
	}

	// A sign-in with an interface key has no plan limits and a known absence of identity.
	account, methods = runCodexProbeAs(t, `{"type":"apiKey"}`, limits)
	if account.subject != "" || account.read || !account.known || slices.Contains(methods, "account/rateLimits/read") {
		t.Fatalf("A sign-in with an interface key became %+v after %q.", account, methods)
	}
}

// A Claude Code session reports the forwarded rate-limit event of its own session, leaves out
// overage, and its turn's end carries the tokens of each model in disjoint categories. A model that
// the filter refuses joins the row without a model.
func TestClaudeLiveLimitsAndTurnUsage(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	update := func(session, kind string) acpFields {
		return acpFields{"method": "session/update", "params": acpFields{"sessionId": session, "update": acpFields{
			"sessionUpdate": "usage_update", "used": 1000, "size": 200000,
			"_meta": acpFields{"_claude/rateLimit": acpFields{
				"status": "allowed_warning", "resetsAt": 1900000000, "rateLimitType": kind, "utilization": 0.91,
			}},
		}}}
	}
	count := func(input, cached, write, output int) acpFields {
		return acpFields{"totalTokens": input + cached + write + output, "inputTokens": input, "cachedInputTokens": cached,
			"cachedWriteTokens": write, "outputTokens": output, "reasoningOutputTokens": 0}
	}
	script := acpAutoScript().turn(acpFixtureGoal).
		frame(update(acpFixtureSession, "overage")).
		frame(update("another-session", "five_hour")).
		frame(update(acpFixtureSession, "seven_day")).
		reply(acpFields{"stopReason": "end_turn", "_meta": acpFields{"quota": acpFields{
			"token_count": count(1, 2, 3, 4),
			"model_usage": []acpFields{
				{"model": "claude-fixture", "token_count": count(10, 200, 30, 40)},
				{"model": "claude-" + acpFixturePrivate, "token_count": count(1, 1, 1, 1)},
				{"model": "claude-other-" + acpFixturePrivate, "token_count": count(2, 2, 2, 2)},
			},
		}}})
	f := build.start(t, script)
	var mu sync.Mutex
	var readings []*linkv1.AccountLimitReading
	session, err := openSessionWithSetup(f.ctx, f.guard, f.dir, acpSessionSetup{Limits: func(reading *linkv1.AccountLimitReading) {
		mu.Lock()
		readings = append(readings, reading)
		mu.Unlock()
	}})
	requireACPSession(t, session, err)
	session.filter = *descriptionFixtureFilter()
	choices, err := session.configure(f.ctx, f.command(linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW))
	requireACPChoices(t, choices, err, "auto", "local", "medium")
	reply := requireACPPrompt(t, f, session, acpFixtureGoal, OutputOptions{})
	requireACPOutcome(t, f.ctx, reply, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)

	mu.Lock()
	got := readings
	mu.Unlock()
	if len(got) != 1 || got[0].GetKey() != "seven_day" || got[0].GetSignal() != linkv1.LimitSignal_LIMIT_SIGNAL_WARNING ||
		got[0].GetUsedBasisPoints() != 9100 || got[0].GetResetsAt().GetSeconds() != 1900000000 || got[0].GetWindowMinutes() != 10080 {
		t.Fatalf("The live readings were %v, want seven_day of this session only.", got)
	}
	usage := session.takeTurnUsage(reply)
	if len(usage) != 2 ||
		usage[0].GetModelId() != "claude-fixture" || usage[0].GetInputTokens() != 10 || usage[0].GetCacheReadTokens() != 200 ||
		usage[0].GetCacheWriteTokens() != 30 || usage[0].GetOutputTokens() != 40 ||
		usage[1].ModelId != nil || usage[1].GetInputTokens() != 3 || usage[1].GetOutputTokens() != 3 {
		t.Fatalf("The turn's usage was %v.", usage)
	}
	if session.takeTurnUsage(reply) != nil {
		t.Fatal("The turn's usage was taken twice.")
	}
}

// Codex counts cached input inside input and has no cache writes.
func TestCodexTurnUsageRows(t *testing.T) {
	t.Parallel()
	number := func(value float64) *float64 { return &value }
	var row acpQuotaRow
	row.Model = "gpt-fixture"
	row.TokenCount = &acpQuotaCount{InputTokens: number(1000), CachedInputTokens: number(600), OutputTokens: number(50)}
	usage := normalizeTurnUsage(turnUsageRows(codexHarness, []acpQuotaRow{row}), nil)
	if len(usage) != 1 || usage[0].GetInputTokens() != 400 || usage[0].GetCacheReadTokens() != 600 ||
		usage[0].CacheWriteTokens == nil || usage[0].GetCacheWriteTokens() != 0 || usage[0].GetOutputTokens() != 50 {
		t.Fatalf("The Codex row became %v.", usage)
	}
	row.TokenCount.CachedInputTokens = number(2000)
	usage = normalizeTurnUsage(turnUsageRows(codexHarness, []acpQuotaRow{row}), nil)
	if len(usage) != 1 || usage[0].InputTokens != nil || usage[0].GetCacheReadTokens() != 2000 {
		t.Fatalf("An inconsistent Codex row became %v, want unknown noncached input.", usage)
	}
}

func claudeCompanionLines(email string) []string {
	account := map[string]any{"organization": "Fixture " + acpFixturePrivate}
	if email != "" {
		account["email"] = email
	}
	initialize, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": "lgtm-usage-1",
		"response": map[string]any{"commands": []any{}, "account": account},
	}})
	usage, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": "lgtm-usage-2",
		"response": map[string]any{
			"session": map[string]any{}, "subscription_type": "max", "rate_limits_available": true, "behaviors": nil,
			"rate_limits": map[string]any{
				"five_hour":            map[string]any{"utilization": 23.5, "resets_at": usageFixtureReset},
				"seven_day":            map[string]any{"utilization": nil, "resets_at": nil},
				"seven_day_opus":       map[string]any{"utilization": 100, "resets_at": "2026-12-05T00:00:00.5Z"},
				"seven_day_oauth_apps": map[string]any{"utilization": 5, "resets_at": nil},
				"extra_usage":          map[string]any{"is_enabled": true, "utilization": 50},
			},
		},
	}})
	return []string{`{"type":"system","subtype":"init"}`, string(initialize), string(usage)}
}

// addUsageCompanion adds a companion named claude to launch: a script that writes lines and then
// reads its input until it closes.
func addUsageCompanion(t *testing.T, launch *adapterLaunch, root string, lines ...string) {
	t.Helper()
	dir, err := os.MkdirTemp(root, "companion-")
	if err != nil {
		t.Fatal(err)
	}
	var script strings.Builder
	script.WriteString("#!/bin/sh\n")
	for _, line := range lines {
		if strings.Contains(line, "'") {
			t.Fatal("A companion line holds a quote.")
		}
		script.WriteString("printf '%s\\n' '" + line + "'\n")
	}
	script.WriteString("while read -r line; do :; done\n")
	path := filepath.Join(dir, adapterCompanionName)
	if err := os.WriteFile(path, []byte(script.String()), 0o500); err != nil {
		t.Fatal(err)
	}
	if launch.Members == nil {
		launch.Members = map[string][32]byte{}
	}
	launch.Members[path] = sha256.Sum256([]byte(script.String()))
}

// runCodexProbe answers the Codex probe with limits on pipes, and returns what it read and the
// methods that it called.
func runCodexProbe(t *testing.T, limits string) (usageAccount, []string) {
	t.Helper()
	return runCodexProbeAs(t, `{"type":"chatgpt","email":"x","planType":"pro"}`, limits)
}

// runCodexProbeAs is runCodexProbe with the account that account/read answers.
func runCodexProbeAs(t *testing.T, signIn, limits string) (usageAccount, []string) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	var methods []string
	served := make(chan struct{})
	go func() {
		defer close(served)
		defer outW.Close()
		scanner := bufio.NewScanner(inR)
		for scanner.Scan() {
			var request struct {
				ID     *int   `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(scanner.Bytes(), &request) != nil {
				return
			}
			methods = append(methods, request.Method)
			var answer string
			switch request.Method {
			case "initialize":
				answer = `{"method":"account/rateLimits/updated","params":{"rateLimits":{}}}` + "\n" + `{"id":1,"result":{"userAgent":"fixture"}}`
			case "account/read":
				answer = `{"id":2,"result":{"account":` + signIn + `,"requiresOpenaiAuth":true}}`
			case "account/rateLimits/read":
				answer = `{"id":3,"result":` + limits + `}`
			default:
				continue
			}
			if _, err := io.WriteString(outW, answer+"\n"); err != nil {
				return
			}
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	account, err := readCodexAccount(ctx, &guardProcess{Input: inW, Output: outR}, true)
	_ = inW.Close()
	_ = outR.Close()
	<-served
	if err != nil {
		t.Fatalf("The probe failed: %v.", err)
	}
	return account, methods
}

func waitUsageEvent(t *testing.T, mu *sync.Mutex, emitted *[]*linkv1.Event, nth int) *linkv1.AccountUsageObserved {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		seen := 0
		for _, event := range *emitted {
			if observed := event.GetAccountUsageObserved(); observed != nil {
				if seen++; seen == nth {
					mu.Unlock()
					return observed
				}
			}
		}
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("Reading %d was not reported.", nth)
	return nil
}

// A Codex start's relay forwards Codex's output unchanged, reports its limit update as a reading,
// and drops the limits that follow an account update.
func TestCodexUsageRelay(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	root := claimTestRoot(t)
	r, err := New(t.Context(), Options{
		StateDir: root, Limit: 1, RunID: "usage-run", HelperExecutable: build.helper, Filter: fixtureFilter(),
		toolsSocket: shortRunnerSocket(t),
		Emit:        func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = r.Shutdown(ctx)
	})
	first := `{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex",` +
		`"primary":{"usedPercent":91,"windowDurationMins":300,"resetsAt":1900000000},"secondary":null}}}`
	changed := `{"method":"account/updated","params":{"authMode":"chatgpt"}}`
	later := `{"method":"account/rateLimits/updated","params":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":5}}}}`
	script := "#!/bin/sh\nprintf '%s\\n' '" + first + "'\nread -r line\nprintf '%s\\n' \"$line\"\n" +
		"printf '%s\\n' '" + changed + "' '" + later + "'\n"
	codex := filepath.Join(root, "codex-fixture")
	if err := os.WriteFile(codex, []byte(script), 0o500); err != nil {
		t.Fatal(err)
	}
	launch := adapterLaunch{Harness: codexHarness, CodexOverride: codex, Members: map[string][32]byte{codex: sha256.Sum256([]byte(script))}}
	var mu sync.Mutex
	var readings []*linkv1.AccountLimitReading
	done := r.prepareCodexRelay(&launch, func(reading *linkv1.AccountLimitReading) {
		mu.Lock()
		readings = append(readings, reading)
		mu.Unlock()
	})
	relay := launch.CodexOverride
	if relay == codex || filepath.Base(relay) != usageRelayScript || launch.Members[relay] == ([32]byte{}) {
		t.Fatalf("The adapter was not pointed at the relay: %q.", relay)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, relay, "app-server", "--listen", "stdio://")
	cmd.Stdin = strings.NewReader("hello from the adapter\n")
	output, err := cmd.Output()
	if err != nil {
		t.Fatalf("The relay failed: %v.", err)
	}
	if want := first + "\nhello from the adapter\n" + changed + "\n" + later + "\n"; string(output) != want {
		t.Fatalf("The relay forwarded %q, want %q.", output, want)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		got := slices.Clone(readings)
		mu.Unlock()
		if len(got) == 1 {
			if got[0].GetKey() != "codex.primary" || got[0].GetUsedBasisPoints() != 9100 || got[0].GetWindowMinutes() != 300 {
				t.Fatalf("The relayed reading was %v.", got[0])
			}
			// The relay sent the later update right after the account update, so a runner that
			// kept reading would report it within this grace.
			time.Sleep(500 * time.Millisecond)
			mu.Lock()
			count := len(readings)
			mu.Unlock()
			if count != 1 {
				t.Fatalf("%d readings were relayed, want the update before the account update only.", count)
			}
			break
		}
		if len(got) > 1 || time.Now().After(deadline) {
			t.Fatalf("The relay gave %v, want the first update only.", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
	done()
	if _, err := os.Stat(filepath.Dir(relay)); !os.IsNotExist(err) {
		t.Fatal("The relay's folder outlived its start.")
	}
}

// Finding m3 of review s1-conform-account-usage. A probe's complete reading carries the time at
// which its limit request was sent, not the time at which the probe ended, so that a live reading
// that arrived meanwhile is newer and the server keeps it.
func TestUsageProbeSampleTime(t *testing.T) {
	t.Parallel()
	// serve answers each request line of the probe with answer, and waits before the answer to the
	// limit request, whose line contains limitMethod. It returns when that answer was written.
	serve := func(t *testing.T, limitMethod string, answer func(line string) string, read func(*guardProcess) (usageAccount, error)) (usageAccount, time.Time, time.Time) {
		t.Helper()
		inR, inW := io.Pipe()
		outR, outW := io.Pipe()
		var answered time.Time
		served := make(chan struct{})
		go func() {
			defer close(served)
			defer outW.Close()
			scanner := bufio.NewScanner(inR)
			for scanner.Scan() {
				line := scanner.Text()
				reply := answer(line)
				if reply == "" {
					continue
				}
				if strings.Contains(line, limitMethod) {
					time.Sleep(100 * time.Millisecond)
					answered = time.Now()
				}
				if _, err := io.WriteString(outW, reply+"\n"); err != nil {
					return
				}
			}
		}()
		before := time.Now()
		account, err := read(&guardProcess{Input: inW, Output: outR})
		_ = inW.Close()
		_ = outR.Close()
		<-served
		if err != nil {
			t.Fatal(err)
		}
		return account, before, answered
	}
	check := func(t *testing.T, account usageAccount, before, answered time.Time) {
		t.Helper()
		if !account.read || account.sampledAt.Before(before) || !account.sampledAt.Before(answered.Add(-50*time.Millisecond)) {
			t.Fatalf("The reading was sampled at %v, want before the answer at %v.", account.sampledAt, answered)
		}
	}
	t.Run("codex", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		account, before, answered := serve(t, "account/rateLimits/read", func(line string) string {
			switch {
			case strings.Contains(line, `"initialize"`):
				return `{"id":1,"result":{"userAgent":"fixture"}}`
			case strings.Contains(line, `"account/read"`):
				return `{"id":2,"result":{"account":{"type":"chatgpt"},"requiresOpenaiAuth":true}}`
			case strings.Contains(line, `"account/rateLimits/read"`):
				return `{"id":3,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":5,"windowDurationMins":300,"resetsAt":null}},"accountId":"account-fixture"}}`
			}
			return ""
		}, func(process *guardProcess) (usageAccount, error) { return readCodexAccount(ctx, process, true) })
		check(t, account, before, answered)
	})
	t.Run("claude", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		lines := claudeCompanionLines(usageFixtureEmail)
		account, before, answered := serve(t, "get_usage", func(line string) string {
			switch {
			case strings.Contains(line, `"initialize"`):
				return lines[1]
			case strings.Contains(line, `"get_usage"`):
				return lines[2]
			}
			return ""
		}, func(process *guardProcess) (usageAccount, error) { return readClaudeAccount(ctx, process, true) })
		check(t, account, before, answered)
	})
}

func TestOverlappingUsageReadsStayWithTheirAccountAndRevision(t *testing.T) {
	t.Parallel()
	root := claimTestRoot(t)
	first := adapterLaunch{SignIn: &harnessSignIn{SignInID: signInTestID, CredentialRevision: 3}}
	addUsageCompanion(t, &first, root)
	d := describer{stateDir: root, harness: claudeHarness, filter: fixtureFilter()}
	d.start = func(ctx context.Context, _ guardSpec) (*guardProcess, error) {
		// Hold the first read open while another account and a replacement
		// revision of the same account both request their own reading.
		other := d
		other.start = func(context.Context, guardSpec) (*guardProcess, error) { return nil, errGuardAdapter }
		for _, account := range []*harnessSignIn{
			{SignInID: "2b1e0c55-2d6f-4a8e-9c1d-1f2e3a4b5c6d", CredentialRevision: 3},
			{SignInID: signInTestID, CredentialRevision: 4},
		} {
			next := first
			next.SignIn = account
			check, cancel := context.WithTimeout(ctx, time.Second)
			_, err := other.readAccount(check, next, true)
			cancel()
			if !errors.Is(err, errGuardAdapter) {
				t.Errorf("second account did not use its own probe: %v", err)
			}
		}
		return nil, errGuardAdapter
	}
	if _, err := d.readAccount(t.Context(), first, true); !errors.Is(err, errGuardAdapter) {
		t.Fatal("missing first probe")
	}
}

func TestUsageRefreshAfterTurn(t *testing.T) {
	t.Parallel()
	var u runnerUsage
	now := time.Now()
	for _, harness := range []string{"claude", "codex"} {
		account := strings.Repeat("a", 64)
		u.bindSignIn("a", harness, account, "first")
		u.bindSignIn("b", harness, account, "first")
		turn := &linkv1.TurnEnded{StartId: "a", Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED}
		if binding, id, refresh := u.refreshAfter(turn, now); !refresh || binding.harness != harness || id != "first" {
			t.Fatalf("Missing refresh for %s", harness)
		}
		turn.StartId = "b"
		if _, _, refresh := u.refreshAfter(turn, now.Add(time.Minute)); refresh {
			t.Fatal("Concurrent workers requested duplicate probes")
		}
		turn.Outcome = linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT
		if _, _, refresh := u.refreshAfter(turn, now.Add(time.Minute)); !refresh {
			t.Fatal("An unexplained refusal must bypass the cooldown")
		}
		turn.Outcome = linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
		if _, _, refresh := u.refreshAfter(turn, now.Add(5*time.Minute)); !refresh {
			t.Fatal("A new reading is due")
		}
		u.forget("b")
		if _, _, refresh := u.refreshAfter(turn, now.Add(time.Hour)); refresh {
			t.Fatal("A forgotten start must not read an account")
		}
	}
}

func TestCodexEmptyBucketsKeepDefaultWindow(t *testing.T) {
	t.Parallel()
	account, _ := runCodexProbe(t, `{"accountId":"fixture","rateLimitsByLimitId":{},"rateLimits":{"primary":{"usedPercent":17,"windowDurationMins":300}}}`)
	if len(account.limits) != 1 || account.limits[0].GetUsedBasisPoints() != 1700 {
		t.Fatalf("Missing fallback reading: %v", account.limits)
	}
}
