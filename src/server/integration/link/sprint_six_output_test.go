package linktest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks M6, M7 and M8 of sprint 6: a tool call shows its kind, a preview and its whole
// output; older items load in pages; an end names its real reason.
//
// Each case starts a server, a runner and the stand-in, and waits for no limit of the product.
// OlderPages carries 1,300 items through the link. On 2026-11-30 with the race detector it reached
// its first page after 28 seconds, most of them spent by 1,298 tool calls crossing the link.
func TestSprintSixOutput(t *testing.T) {
	t.Parallel()
	t.Run("HelperRecord", parallel(testHelperRecord))
	t.Run("LongToolOutput", parallel(testSprintSixLongToolOutput))
	t.Run("OlderPages", parallel(testSprintSixOlderPages))
	t.Run("FolderReplaced", parallel(testSprintSixFolderReplaced))
}

const (
	sprintSixLongOutputBytes = 300 << 10
	sprintSixLongCommand     = "fixture-listing --all"
	// The thread of OlderPages holds the goal, the tool calls and one answer.
	sprintSixPagedItems = 1300
	sprintSixPagedTools = sprintSixPagedItems - 2
)

// sprintSixLongOutput returns 300 kibibytes of numbered lines with the secret in the middle line,
// the text before the secret, the text after it and the last line.
func sprintSixLongOutput(secret string) (output, before, after, last string) {
	var lines []string
	size := 0
	for n := 1; size < sprintSixLongOutputBytes; n++ {
		line := fmt.Sprintf("line %06d of the long listing in its fixed order\n", n)
		lines = append(lines, line)
		size += len(line)
	}
	middle := len(lines) / 2
	lines[middle] = fmt.Sprintf("line %06d holds %s inside it\n", middle+1, secret)
	output = strings.Join(lines, "")
	cut := strings.Index(output, secret)
	return output, output[:cut], output[cut+len(secret):], strings.TrimSuffix(lines[len(lines)-1], "\n")
}

// sprintSixAllRecords reads every table of the server's database, whatever item added it.
func sprintSixAllRecords(t *testing.T, db *pgx.Conn) []sprintFiveSource {
	t.Helper()
	rows, err := db.Query(t.Context(), "SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_type = 'BASE TABLE'")
	if err != nil {
		t.Fatal("Could not list the tables of the server's database.")
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) == 0 {
		t.Fatal("Could not read the tables of the server's database.")
	}
	var sources []sprintFiveSource
	// Qualify the whole row because a table such as ui_regions can have a column named x.
	for _, table := range tables {
		text := scalar[string](t, db, fmt.Sprintf(
			"SELECT coalesce(string_agg(row_to_json(x.*)::text, E'\\n'), '') FROM %s x", pgx.Identifier{table}.Sanitize()))
		sources = append(sources, sprintFiveSource{"the table " + table, []byte(text)})
	}
	return sources
}

// M6. The stand-in reports a command with 300 kibibytes of output that holds a planted secret.
// The thread shows the kind and the preview. GetToolOutput returns every byte in order, and the
// secret is absent.
func testSprintSixLongToolOutput(t *testing.T) {
	const goal = "sprint six long output goal"
	secret := sprintFiveOutputFirstSignIn[0]
	f := newSprintSixFixture(t, lifecycleOptions{})
	credentials, err := json.Marshal(map[string]map[string]string{"claudeAiOauth": {"accessToken": secret}})
	if err != nil || writeLifecycleFile(f.tools.SignInPath, credentials) != nil {
		t.Fatal("Could not plant the synthetic sign-in value.")
	}
	output, before, after, last := sprintSixLongOutput(secret)
	path := filepath.Join(f.markers, "long-output")
	if os.WriteFile(path, []byte(output), 0o600) != nil {
		t.Fatal("Could not write the long output of the stand-in.")
	}
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Turns = [][]sprintSixAction{{
			{Tool: &sprintSixTool{ID: "long-call", Kind: "execute", Title: "Run the long listing",
				Command: sprintSixLongCommand, OutputFile: path}},
			{Text: "listed\U0001F600"},
		}}
		return config
	}
	lead, _, _ := f.createLead(t, goal)
	f.waitThread(t, lead, "the answer after the long tool call", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(1, "listed")) != nil
	})
	f.idle(t, lead)

	call := sprintSixItem(f.thread(t, lead), func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_TOOLS
	})
	if call == nil {
		t.Fatal("The thread did not show the tool call.")
	}
	tool := call.GetTool()
	if tool.GetKind() != webv1.ToolKind_TOOL_KIND_EXECUTE {
		t.Fatalf("The tool call showed the kind %s, want a command.", tool.GetKind())
	}
	preview := tool.GetPreview()
	if preview == "" || len(preview) > 2<<10 || !strings.Contains(preview, sprintSixLongCommand) || !strings.Contains(preview, last) {
		t.Fatalf("The preview did not hold the command line and the last lines of its output within 2 kibibytes:\n%s", preview)
	}
	if tool.GetOutputCut() || tool.GetOutputBytes() < uint64(len(before)+len(after)) {
		t.Fatal("The tool call did not record the size of its whole output.")
	}

	ctx, cancel := fixtureContext(t, 30*time.Second)
	defer cancel()
	whole, err := f.agents.GetToolOutput(ctx, connect.NewRequest(&webv1.GetToolOutputRequest{AgentId: lead, Item: call.GetNumber()}))
	if err != nil {
		t.Fatalf("The whole output could not be read (%s).", connect.CodeOf(err))
	}
	text := whole.Msg.GetText()
	if whole.Msg.GetCut() || uint64(len(text)) != tool.GetOutputBytes() {
		t.Fatal("The whole output did not match the size that its tool call records.")
	}
	head := strings.Index(text, before)
	if head < 0 || strings.LastIndex(text, after) < head+len(before) {
		t.Fatal("The whole output did not return every byte of the tool's output in order.")
	}
	planted := []sprintFivePlanted{{"the planted sign-in value", secret}}
	requireSprintFiveNothingPlanted(t, planted, []sprintFiveSource{
		{"the whole output", []byte(text)}, {"the preview", []byte(preview)},
	})
	requireSprintFiveNothingPlanted(t, planted, sprintSixAllRecords(t, f.db))
}

// M7. A thread of 1,300 items. The website's pages are read as the website reads them, until no
// older item is left, and every item appears once and in order. The scroll in the browser is
// item W6-2's check.
func testSprintSixOlderPages(t *testing.T) {
	const goal, answer = "sprint six long thread goal", "all files read\U0001F600"
	f := newSprintSixFixture(t, lifecycleOptions{})
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Turns = [][]sprintSixAction{{{Tools: sprintSixPagedTools}, {Text: answer}}}
		return config
	}
	lead, _, _ := f.createLead(t, goal)
	f.log.wait(t, 2*sprintSixWait, "the lead to finish the long turn", lead, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})

	ctx, cancel := fixtureContext(t, 30*time.Second)
	defer cancel()
	watch, err := f.agents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: lead}))
	if err != nil || !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatalf("The thread watch did not begin with a snapshot (%s).", connect.CodeOf(err))
	}
	window := watch.Msg().GetAll()
	_ = watch.Close()
	seen := window.GetItems()
	if !window.GetHasOlderItems() || len(seen) == 0 || len(seen) > 500 {
		t.Fatal("The watch's window did not hold the newest 500 items and say that older items exist.")
	}
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("The older pages did not end.")
		}
		before := seen[0].GetNumber()
		page, err := f.agents.ListThreadItems(ctx, connect.NewRequest(&webv1.ListThreadItemsRequest{AgentId: lead, Before: before}))
		if err != nil {
			t.Fatalf("A page of older items could not be read (%s).", connect.CodeOf(err))
		}
		items := page.Msg.GetItems()
		if len(items) == 0 || len(items) > 200 || items[len(items)-1].GetNumber() >= before {
			t.Fatal("A page did not hold up to 200 items before the oldest item read.")
		}
		seen = append(slices.Clone(items), seen...)
		if !page.Msg.GetHasOlderItems() {
			break
		}
	}

	if len(seen) != sprintSixPagedItems {
		t.Fatalf("The window and its pages held %d items, want %d.", len(seen), sprintSixPagedItems)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i].GetNumber() <= seen[i-1].GetNumber() {
			t.Fatal("An item appeared twice or out of order.")
		}
	}
	if seen[0].GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER || goalPart(seen[0].GetText()) != goal ||
		!sprintSixAgentText(1, answer)(seen[len(seen)-1]) {
		t.Fatal("The pages did not begin with the goal and end with the answer.")
	}
	for n, item := range seen[1 : len(seen)-1] {
		if item.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_TOOLS || item.GetTool().GetTitle() != fmt.Sprintf("Read file-%05d", n+1) {
			t.Fatal("A tool call of the long thread was missing or out of order.")
		}
	}
}

// M8. The lead's folder is replaced before a later turn. The lead is failed with "folder
// changed", and the message never reaches the replaced folder.
func testSprintSixFolderReplaced(t *testing.T) {
	const goal, message = "sprint six folder goal", "sprint six message after the replacement"
	f := newSprintSixFixture(t, lifecycleOptions{})
	// The later turn holds after its prompt arrived and before its start report, so the folder is
	// replaced while that turn runs. A runner that checks the folder only before it writes a
	// prompt does not see the change; the start report names the replaced folder.
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Turns = [][]sprintSixAction{
			{{Text: "goal answer"}},
			{{Mark: "later-held"}, {Wait: "replaced"}, {Report: true}, {Text: "answer after the replacement"}},
		}
		return config
	}
	lead, start, _ := f.createLead(t, goal)
	f.idle(t, lead)

	if _, err := f.message(t, lead, message); err != nil {
		t.Fatalf("The message to the idle lead was refused (%s).", connect.CodeOf(err))
	}
	f.waitMarker(t, start, "later-held")
	// Since stage 1, part 5, the lead of a work project works in its worktree, so the folder that
	// is replaced is the worktree ("A project works in its own worktree and on its own branch" in
	// docs/specs/2026-12-01-repositories-in-full-design.md).
	folder := f.log.latest(lead).GetWorktreePath()
	if folder == "" || os.Rename(folder, folder+"-replaced") != nil {
		t.Fatal("Could not move the lead's worktree away.")
	}
	sprintFiveGitInit(t, folder)
	f.release(t, start, "replaced")
	f.log.wait(t, sprintSixWait, "the lead to fail with a changed folder", lead,
		lifecycleFailed(webv1.AgentFailureReason_AGENT_FAILURE_REASON_FOLDER_CHANGED, false, false))
	requireSprintSixPrompts(t, f.journal(t, start), "session/new", goal, message)
	if slices.ContainsFunc(f.thread(t, lead), func(item *webv1.ThreadItem) bool {
		return strings.Contains(item.GetText(), "answer after the replacement")
	}) {
		t.Fatal("The thread shows output of the turn whose folder was replaced.")
	}
}

func testHelperRecord(t *testing.T) {
	f := newSprintSixFixture(t, lifecycleOptions{})
	configureGovernedLead(t, f, false)
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Turns = [][]sprintSixAction{{{Tool: &sprintSixTool{ID: "child", Name: "Agent", Kind: "think", Title: "Search"}}, {Text: "continued"}}}
		return config
	}
	lead, start, _ := f.createLead(t, "Check the helper record")
	f.waitThread(t, lead, "the reply after the helper", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(1, "continued")) != nil
	})
	f.idle(t, lead)
	f.requireOpened(t, start, "session/new", "")
	items := f.thread(t, lead)
	if sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetTool().GetTitle() == "Built-in helper started" }) == nil {
		t.Error("missing helper start record")
	}
	item := sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetTool().GetTitle() == "Built-in helper request" })
	if item == nil || item.GetTool().GetStatus() != webv1.ToolStatus_TOOL_STATUS_COMPLETED {
		t.Fatal("the agent thread lost the completed helper call")
	}
}
