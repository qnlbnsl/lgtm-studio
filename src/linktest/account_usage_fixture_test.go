package linktest

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of stage 1, part 4: usage of each account
// (docs/specs/2026-12-01-account-usage-design.md, "How part 4 is proven done"). They run the real
// server and the real client against a real PostgreSQL, on the fixture of sprint 8, where the
// machine describes Claude Code and Codex.
//
// The stand-in plays the programs through which the client reads an account. The fixture puts two
// copies of it into the scripts folder: claude, the companion of Claude Code, and codex, the pinned
// Codex program. The scripted launch offers them to the client beside the adapter. Their answers
// are the files usage-claude.json and usage-codex.json in the same folder, which a check rewrites
// to change the account or its limits. Each read is appended to usage-claude.log or usage-codex.log.
//
// The checks choose these readings of the design:
//   - The bell of the website derives its entries from the account watch (results of s1-usage-web).
//     The paired check of U3 observes that watch: one row per account, the window above 90 percent
//     with its key, no second row for a duplicate report, and a fresh reading below the threshold.
//   - Time is controlled through the reset times of the readings, which lie hours or days ahead.
//   - The findings of U5 wait for s1-usage-findings and are not checked here.

const (
	accountUsageEmailA  = "owner-a@example.test"
	accountUsageEmailB  = "owner-b@example.test"
	accountUsageOrg     = "organization-fixture"
	accountUsageCodexA  = "codex-account-fixture-a"
	accountUsageOpus    = "claude-opus-5-5"
	accountUsageSol     = "gpt-6.2-sol"
	accountUsageUnknown = "fixture-unknown-model"
)

// accountUsageTurn mirrors one usage turn of the stand-in (testdata/stand-in/usage.go).
type accountUsageTurn struct {
	Quota        []map[string]any `json:"quota,omitempty"`
	NoUsageLeft  bool             `json:"no_usage_left,omitempty"`
	RateLimits   []map[string]any `json:"rate_limits,omitempty"`
	CodexUpdates []map[string]any `json:"codex_updates,omitempty"`
}

// accountUsageClaude is usage-claude.json: the account and the answer of get_usage.
type accountUsageClaude struct {
	Email        string `json:"email"`
	Organization string `json:"organization"`
	Usage        any    `json:"usage"`
}

// accountUsageCodex is usage-codex.json: the account's type and the answer of
// account/rateLimits/read.
type accountUsageCodex struct {
	Type   string `json:"type"`
	Limits any    `json:"limits"`
}

// accountUsageFixture is the fixture of sprint 8 with the companions of both harnesses.
type accountUsageFixture struct {
	*sprintEightFixture
	usage lgtmv1connect.UsageServiceClient
	// from and until bound every period that the checks ask for.
	from, until time.Time
	// plan gives the usage turns of a start, or nil.
	plan func(id string, start *linkv1.StartAgent) []accountUsageTurn
}

// newAccountUsageFixture starts the fixture of sprint 8, installs the companions with account A of
// each harness below every threshold, rescans, and waits until the server holds both accounts with
// their first readings.
func newAccountUsageFixture(t *testing.T) *accountUsageFixture {
	t.Helper()
	return accountUsageWithHarnesses(t, false)
}

func accountUsageWithHarnesses(t *testing.T, interactive bool) *accountUsageFixture {
	t.Helper()
	eight := newSprintEightFixture(t)
	now := time.Now()
	f := &accountUsageFixture{sprintEightFixture: eight, from: now.Add(-time.Hour), until: now.Add(2 * time.Hour),
		usage: lgtmv1connect.NewUsageServiceClient(copyProjectHTTPClient(eight.server.HTTPClient), eight.server.URL)}
	life := eight.sprintSixFixture.lifecycleFixture
	life.mu.Lock()
	life.scenario = f.scenario
	life.mu.Unlock()

	// Adding an account triggers its own probe. Finish that probe before
	// installing the usage readers so the rescan reads each limit once.
	if interactive {
		configureGovernedLead(t, f.sprintSixFixture, false)
	} else {
		f.prepareProjectAccounts(t, false)
	}
	standIn, err := os.ReadFile(f.tools.AdapterPath)
	if err != nil {
		t.Fatal("Could not read the stand-in to copy it.")
	}
	for _, name := range []string{"claude", "codex"} {
		if os.WriteFile(filepath.Join(f.scripts, name), standIn, 0o700) != nil {
			t.Fatal("Could not install a copy of the stand-in as a program that reads an account.")
		}
	}
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{
		"five_hour": {42, accountUsageHours(3)}, "seven_day": {10, accountUsageHours(100)}}))
	f.setCodex(t, codexLimits(accountUsageCodexA, codexBucket("codex", 30, accountUsageHours(4), 55, accountUsageHours(120))))
	f.rescan(t)
	f.account(t, "claude", "the first reading of the Claude Code account", func(account *webv1.AccountUsage) bool {
		return account.GetAccountId() != "" && accountUsageLimit(account, "five_hour").GetUsedBasisPoints() == 4200
	})
	f.account(t, "codex", "the first reading of the Codex account", func(account *webv1.AccountUsage) bool {
		return account.GetAccountId() != "" && accountUsageLimit(account, "codex.primary").GetUsedBasisPoints() == 3000
	})
	return f
}

// scenario writes the configuration of sprint 8 and adds the start's usage turns.
func (f *accountUsageFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	body := f.sprintEightFixture.scenario(id, start)
	plan := f.plan
	if plan == nil {
		return body
	}
	turns := plan(id, start)
	if turns == nil {
		return body
	}
	var config map[string]any
	if json.Unmarshal(body, &config) != nil {
		panic("the stand-in configuration cannot be decoded")
	}
	config["usage"] = map[string]any{"turns": turns}
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// accountUsageHours is a whole second some hours from now, as a reset time.
func accountUsageHours(hours int) time.Time {
	return time.Now().Add(time.Duration(hours) * time.Hour).Truncate(time.Second)
}

// claudeWindow is one plan window of get_usage: utilization from 0 to 100 and an ISO 8601 reset.
type claudeWindow struct {
	utilization float64
	resets      time.Time
}

// claudeUsage is the answer of get_usage with the named windows.
func claudeUsage(windows map[string]claudeWindow) map[string]any {
	limits := make(map[string]any, len(windows))
	for key, window := range windows {
		limits[key] = map[string]any{"utilization": window.utilization, "resets_at": window.resets.UTC().Format(time.RFC3339)}
	}
	return map[string]any{"rate_limits_available": true, "rate_limits": limits}
}

// codexBucket is one bucket of Codex's limits with a primary window of 300 minutes and a secondary
// window of a week, used percentages and Unix reset seconds.
func codexBucket(id string, primary float64, primaryReset time.Time, secondary float64, secondaryReset time.Time) map[string]any {
	return map[string]any{"limitId": id,
		"primary":   map[string]any{"usedPercent": primary, "windowDurationMins": 300, "resetsAt": primaryReset.Unix()},
		"secondary": map[string]any{"usedPercent": secondary, "windowDurationMins": 10080, "resetsAt": secondaryReset.Unix()},
	}
}

// codexLimits is the answer of account/rateLimits/read for a verified account with one bucket.
func codexLimits(account string, bucket map[string]any) map[string]any {
	return map[string]any{"accountId": account, "rateLimitsByLimitId": map[string]any{bucket["limitId"].(string): bucket}}
}

// claudeRateLimit is one forwarded rate-limit event of Claude Code.
func claudeRateLimit(kind, status string, utilization float64, resets time.Time) map[string]any {
	return map[string]any{"status": status, "rateLimitType": kind, "utilization": utilization, "resetsAt": resets.Unix()}
}

// quotaRow is one row of _meta.quota.model_usage.
func quotaRow(model string, input, cachedInput, cachedWrite, output uint64) map[string]any {
	return map[string]any{"model": model, "token_count": map[string]any{"inputTokens": input,
		"cachedInputTokens": cachedInput, "cachedWriteTokens": cachedWrite, "outputTokens": output}}
}

func (f *accountUsageFixture) setClaude(t *testing.T, email string, usage any) {
	t.Helper()
	f.writeAnswers(t, "usage-claude.json", accountUsageClaude{Email: email, Organization: accountUsageOrg, Usage: usage})
}

func (f *accountUsageFixture) setCodex(t *testing.T, limits any) {
	t.Helper()
	f.writeAnswers(t, "usage-codex.json", accountUsageCodex{Type: "chatgpt", Limits: limits})
}

func (f *accountUsageFixture) writeAnswers(t *testing.T, name string, answers any) {
	t.Helper()
	body, err := json.Marshal(answers)
	if err != nil || writeLifecycleFile(filepath.Join(f.scripts, name), body) != nil {
		t.Fatal("Could not write the answers of a program that reads an account.")
	}
}

// reads counts the lines of a usage log that hold text.
func (f *accountUsageFixture) reads(name, text string) int {
	data, err := os.ReadFile(filepath.Join(f.scripts, name))
	if err != nil {
		return 0
	}
	count := 0
	for line := range bytes.Lines(data) {
		if strings.TrimSpace(string(line)) == text {
			count++
		}
	}
	return count
}

// rescan asks the machine through the protected rescan to describe its harnesses again.
func (f *accountUsageFixture) rescan(t *testing.T) {
	t.Helper()
	req := connect.NewRequest(&webv1.ScanClientHarnessesRequest{Id: f.id})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.page.ScanClientHarnesses(t.Context(), req); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}
}

// accounts reads one snapshot of the account watch.
func (f *accountUsageFixture) accounts(t *testing.T) []*webv1.AccountUsage {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	watch, err := f.usage.WatchAccountUsage(ctx, connect.NewRequest(&webv1.WatchAccountUsageRequest{}))
	if err != nil {
		t.Fatalf("The account watch could not be opened (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("The account watch sent no snapshot (%v).", watch.Err())
	}
	return watch.Msg().GetAll().GetAccounts()
}

// rows matches the managed Claude sign-in by account and local Codex usage by machine.
func (f *accountUsageFixture) rows(accounts []*webv1.AccountUsage, harness string) []*webv1.AccountUsage {
	var rows []*webv1.AccountUsage
	for _, account := range accounts {
		matches := account.GetClientId() == f.id
		if harness == "claude" {
			matches = account.GetSignInId() == f.claudeAccount
		}
		if matches && account.GetHarness() == harness {
			rows = append(rows, account)
		}
	}
	return rows
}

// account waits until the machine's row of a harness holds, and returns it.
func (f *accountUsageFixture) account(t *testing.T, harness, what string, ready func(*webv1.AccountUsage) bool) *webv1.AccountUsage {
	t.Helper()
	var found *webv1.AccountUsage
	waitFor(t, sprintSixWait, what, func() bool {
		rows := f.rows(f.accounts(t), harness)
		found = nil
		if len(rows) == 1 && ready(rows[0]) {
			found = rows[0]
		}
		return found != nil
	})
	return found
}

// accountUsageLimit returns an account's window of a key, or nil.
func accountUsageLimit(account *webv1.AccountUsage, key string) *webv1.AccountUsageLimit {
	for _, limit := range account.GetLimits() {
		if limit.GetKey() == key {
			return limit
		}
	}
	return nil
}

// accountUsageAround reports whether a window resets some hours from now, within ten minutes.
func accountUsageAround(limit *webv1.AccountUsageLimit, hours int) bool {
	if limit.GetResetsAt() == nil {
		return false
	}
	return limit.GetResetsAt().AsTime().Sub(time.Now().Add(time.Duration(hours)*time.Hour)).Abs() < 10*time.Minute
}

// startedWorker waits for a call of start_worker that must succeed, and returns its result's fields.
func (f *accountUsageFixture) startedWorker(t *testing.T, startID, name string) map[string]any {
	t.Helper()
	record := f.started(t, startID, name)
	var fields map[string]any
	if json.Unmarshal([]byte(record.text()), &fields) != nil {
		t.Fatalf("The result of the call %s is not a JSON object: %s", name, record.text())
	}
	return fields
}

// breakdown asks for the usage of the fixture's period.
func (f *accountUsageFixture) breakdown(t *testing.T, group webv1.UsageDimension, filters ...*webv1.UsageFilter) *webv1.GetUsageResponse {
	t.Helper()
	reply, err := f.usage.GetUsage(t.Context(), connect.NewRequest(&webv1.GetUsageRequest{
		From: timestamppb.New(f.from), Until: timestamppb.New(f.until), GroupBy: group, Filters: filters}))
	if err != nil {
		t.Fatalf("GetUsage failed (%s).", connect.CodeOf(err))
	}
	return reply.Msg
}

func usageFilter(dimension webv1.UsageDimension, key string) *webv1.UsageFilter {
	return &webv1.UsageFilter{Dimension: dimension, Key: key}
}

// usageGroups maps a breakdown's groups by their keys.
func usageGroups(reply *webv1.GetUsageResponse) map[string]*webv1.UsageAmount {
	groups := make(map[string]*webv1.UsageAmount, len(reply.GetGroups()))
	for _, group := range reply.GetGroups() {
		groups[group.GetKey()] = group.GetAmount()
	}
	return groups
}

// toolRefusal returns the kind of the server's refusal of a call of an agent's tool that matches,
// read from the reply that the relay forwarded.
func (f *accountUsageFixture) toolRefusal(agentID string, match func(*linkv1.CallToolRequest) bool) linkv1.ToolRefusalKind {
	kind := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNSPECIFIED
	for _, call := range f.relay.sideCalls() {
		request, ok := call.request.(*linkv1.CallToolRequest)
		reply, answered := call.reply.(*linkv1.CallToolResponse)
		if call.method == "CallTool" && !call.failed && ok && answered && request.GetAgentId() == agentID && match(request) {
			kind = reply.GetRefusal().GetKind()
		}
	}
	return kind
}

// usageStandIn runs a copy of the stand-in under a name, writes each request, closes its input,
// and returns its output lines.
func usageStandIn(t *testing.T, program string, args []string, requests ...any) []map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, args...)
	var input bytes.Buffer
	for _, request := range requests {
		line, err := json.Marshal(request)
		if err != nil {
			t.Fatal("Could not encode a request to the stand-in.")
		}
		input.Write(append(line, '\n'))
	}
	cmd.Stdin = &input
	output, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		t.Fatal("Could not start the stand-in.")
	}
	var lines []map[string]any
	scanner := bufio.NewScanner(output)
	for scanner.Scan() {
		var line map[string]any
		if json.Unmarshal(scanner.Bytes(), &line) != nil {
			t.Fatalf("The stand-in wrote a line that is not JSON: %s", scanner.Text())
		}
		lines = append(lines, line)
	}
	_, _ = io.Copy(io.Discard, output)
	if cmd.Wait() != nil {
		t.Fatal("The stand-in did not end cleanly when its input ended.")
	}
	return lines
}

// TestAccountUsageStandIn proves the stand-in's companion of Claude Code and its Codex app-server,
// so that a paired check that fails names the product and not the stand-in. It needs no database.
func TestAccountUsageStandIn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	standIn, err := os.ReadFile(buildSprintSixStandIn(t, t.TempDir()))
	if err != nil {
		t.Fatal("Could not read the stand-in.")
	}
	claude, codex := filepath.Join(dir, "claude"), filepath.Join(dir, "codex")
	for _, path := range []string{claude, codex} {
		if os.WriteFile(path, standIn, 0o700) != nil {
			t.Fatal("Could not copy the stand-in.")
		}
	}
	resets := accountUsageHours(3)
	f := &accountUsageFixture{sprintEightFixture: &sprintEightFixture{sprintSevenFixture: &sprintSevenFixture{
		sprintSixFixture: &sprintSixFixture{lifecycleFixture: &lifecycleFixture{scripts: dir}}}}}
	f.setClaude(t, accountUsageEmailA, claudeUsage(map[string]claudeWindow{"five_hour": {42, resets}}))
	f.setCodex(t, codexLimits(accountUsageCodexA, codexBucket("codex", 30, resets, 55, resets)))

	lines := usageStandIn(t, claude, []string{"--output-format", "stream-json"},
		map[string]any{"type": "control_request", "request_id": "one", "request": map[string]any{"subtype": "initialize"}},
		map[string]any{"type": "control_request", "request_id": "two", "request": map[string]any{"subtype": "get_usage", "skip_behaviors": true}})
	body, _ := json.Marshal(lines)
	if len(lines) != 2 || !strings.Contains(string(body), accountUsageEmailA) || !strings.Contains(string(body), `"five_hour"`) ||
		!strings.Contains(string(body), resets.UTC().Format(time.RFC3339)) {
		t.Fatalf("The companion answered %s, want the account and its window.", body)
	}
	if f.reads("usage-claude.log", "control_request get_usage") != 1 {
		t.Fatal("The companion did not log its read of the limits.")
	}

	update := map[string]any{"method": "account/rateLimits/updated", "params": map[string]any{"rateLimits": map[string]any{"limitId": "codex"}}}
	lines = usageStandIn(t, codex, []string{"app-server"},
		map[string]any{"id": 1, "method": "initialize", "params": map[string]any{}},
		map[string]any{"method": "initialized"},
		map[string]any{"id": 2, "method": "account/read", "params": map[string]any{}},
		map[string]any{"id": 3, "method": "account/rateLimits/read"},
		map[string]any{"method": "standin/echo", "params": update})
	body, _ = json.Marshal(lines)
	if len(lines) != 4 || !strings.Contains(string(body), `"chatgpt"`) || !strings.Contains(string(body), accountUsageCodexA) ||
		lines[3]["method"] != "account/rateLimits/updated" {
		t.Fatalf("The Codex stand-in answered %s, want the account, its limits and the echoed update.", body)
	}
	if !slices.Equal([]int{f.reads("usage-codex.log", "account/read"), f.reads("usage-codex.log", "account/rateLimits/read")}, []int{1, 1}) {
		t.Fatal("The Codex stand-in did not log its reads.")
	}
}
