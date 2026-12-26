package linktest

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// A project goes from an agreed statement to a finished screen without help from the owner. The
// first build passes its suite, but a real browser shows that a narrow window cuts off its button.
// The failed review makes one repair. The build before the repair and the untested repair cannot
// finish the task. The owner closed the window after the agreement, and follows the finished task
// from a new one.
//
// The agents are scripted, so this proves the path and not what a model would do. It starts six
// agents, two machines and a browser four times, so it takes longer than 20 seconds.
func TestFailedScreenIsRepairedWithoutTheOwner(t *testing.T) {
	t.Parallel()
	const (
		goal      = "Show Save in a narrow window"
		statement = "Save is fully visible in a window that is 360 pixels wide."
		first     = "Check the first build in a narrow window."
		second    = "Check the repaired build in a narrow window."
		cut       = "<!doctype html><style>body{margin:0}button{margin-left:320px;width:120px}</style><button>Save</button>\n"
		fits      = "<!doctype html><style>body{margin:0}button{width:120px}</style><button>Save</button>\n"
	)
	f := newTestingFixtureWithReviewer(t, true)
	board := &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: f.sprintSevenFixture,
		work: lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}}
	definition := f.commitSuites(t, f.suiteOf("unit", map[string][]testingStep{"save": {{Print: "Save stores the form."}}}, nil))
	call := func(tool, name string) sprintNineAction {
		return nineCall(sprintSevenCall{Tool: tool, Result: name, ArgumentsFile: "args-" + name})
	}
	f.plans[goal] = [][]sprintNineAction{append(testingPropose(),
		nineCall(sprintSevenCall{Tool: "write_end_result", Result: "written", Arguments: map[string]any{
			"statements": []any{map[string]any{"text": statement}}}}),
		nineWait(partThreeAAgreed), nine(partThreeANoScreenChanges()),
		nineCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
			"name": "Narrow window", "goal": "Show Save.", "statements": []any{1}}}),
		call("add_tasks", "tasks"), call("start_worker", "builder"),
		call("start_worker", "first-reviewer"), call("start_worker", "second-reviewer"))}
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.scenario(id, start, again)
		if strings.HasSuffix(start.GetGoal(), first) || strings.HasSuffix(start.GetGoal(), second) {
			config.Turns = [][]sprintNineAction{{nineWhere("where"), call("finish_task", "verdict"), call("finish_task", "verdict-again")}}
			return config
		}
		if again || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
			return config
		}
		config.Turns = [][]sprintNineAction{
			{nineWriteFile("screen.html", cut), testingRun("first-run", nil), nineWhere("built"), call("finish_task", "submitted")},
			{nineWriteFile("screen.html", fits), nineWhere("repaired"), call("finish_task", "old-build"), call("finish_task", "untested"),
				testingRun("second-run", nil), call("finish_task", "submitted-again")},
		}
		return config
	}
	_, lead, project := f.createLead(t, goal)
	f.approveFirst(t, lead, definition)
	board.succeeded(t, lead, "written")

	// The owner reads the statement in a window, agrees, and closes the window.
	openProject(t, f.server.URL, "agree", "/p/"+project+"/status/result", statement)
	waitFor(t, sprintSixWait, "the agreed end result", func() bool {
		return board.stage(t, project).GetEndResult().GetAgreedAt() != nil
	})
	f.release(t, lead, partThreeAAgreed)
	sprintID := partThreeAText(board.succeeded(t, lead, "plan"), "sprint_id")
	restore := board.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
		workflow["settings"].(map[string]any)["tests"] = true
	})
	defer restore()
	task := partThreeATask("Save button", "build", []string{"screen.html"})
	task["statements"] = []any{1}
	f.writeArguments(t, lead, "args-tasks", map[string]any{"sprint_id": sprintID, "tasks": []any{task}})
	taskID := partThreeATaskIDs(t, board.succeeded(t, lead, "tasks"))["1.1"]
	f.writeArguments(t, lead, "args-builder", map[string]any{"role": "builder", "task_id": taskID})
	builder := partThreeAText(board.succeeded(t, lead, "builder"), "worker_id")
	start := f.nextStart(t, builder, 0)
	finish := func(name, commit string) {
		f.writeArguments(t, start, "args-"+name, map[string]any{
			"task_id": taskID, "outcome": "complete", "summary": "Save is visible.", "commit": commit})
	}
	submitted := func(name string) {
		t.Helper()
		if state := partThreeAText(board.succeeded(t, start, name), "state"); state != "review" {
			t.Fatalf("The task entered %q after %s, want review.", state, name)
		}
	}
	// The server may reopen the first reviewer for the repair, so each review reads its own start.
	reviews := make(map[string]int)
	// check starts a reviewer on a build, and looks at that build in a real browser. The reviewer
	// reports what the browser showed, twice.
	check := func(name, task string, review *webv1.Task, commit, verdict string, right string) string {
		t.Helper()
		f.writeArguments(t, lead, "args-"+name, map[string]any{"role": "reviewer", "task_id": review.GetId(), "task": task})
		reviewer := partThreeAText(board.succeeded(t, lead, name), "worker_id")
		reviewing := f.nextStart(t, reviewer, reviews[reviewer])
		reviews[reviewer]++
		where := f.where(t, reviewing, "where")
		if where.Head != commit {
			t.Fatalf("The reviewer looks at %s, want the submitted build %s.", where.Head, commit)
		}
		seen := runPairedBrowser(t, f.server.URL, "measure", measureScreenScript, "LGTM_SCREEN="+filepath.Join(where.Folder, "screen.html"))
		if seen != right {
			t.Fatalf("The browser showed the right edge of Save at %s pixels, want %s.", seen, right)
		}
		summary := "The right edge of Save is at " + seen + " of 360 pixels."
		if verdict == "pass" {
			summary = passedChecks(review, summary)
		}
		arguments := map[string]any{"task_id": review.GetId(), "outcome": "complete", "summary": summary, "verdict": verdict, "grade": 7}
		f.writeArguments(t, reviewing, "args-verdict", arguments)
		board.succeeded(t, reviewing, "verdict")
		f.writeArguments(t, reviewing, "args-verdict-again", arguments)
		if again := board.called(t, reviewing, "verdict-again"); !again.refused() {
			t.Fatalf("The second report of the verdict was accepted: %s", again.Result)
		}
		return summary
	}

	run := f.ended(t, f.runID(t, start, "first-run"))
	requireRunState(t, run, poolPassed)
	folder := f.where(t, start, "built").Folder
	before := sprintNineCommit(t, folder, "Add Save")
	finish("submitted", before)
	submitted("submitted")
	failed := board.reviewOf(t, project, taskID)
	observed := check("first-reviewer", first, failed, before, "changes", "440")

	board.waitPrompt(t, start, "the repair with what the browser showed", "asks for changes", observed)
	f.where(t, start, "repaired")
	after := sprintNineCommit(t, folder, "Keep Save inside a narrow window")
	// The builder's script waits for the arguments of these calls in this order.
	for _, refused := range []struct{ name, commit string }{{"old-build", before}, {"untested", after}} {
		name, commit := refused.name, refused.commit
		finish(name, commit)
		board.refusedWith(t, start, builder, name, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED,
			func(req *linkv1.CallToolRequest) bool { return req.GetFinishTask().GetCommit() == commit })
	}
	repeated := f.ended(t, f.runID(t, start, "second-run"))
	requireRunState(t, repeated, poolPassed)
	finish("submitted-again", after)
	submitted("submitted-again")
	passed := board.reviewOf(t, project, taskID, failed.GetId())
	check("second-reviewer", second, passed, after, "pass", "120")
	done := board.task(t, project, "1.1", "the repaired task to be done", func(task *webv1.Task) bool {
		return task.GetState() == webv1.TaskState_TASK_STATE_DONE
	})

	if done.GetCommit() != after || done.GetTestRunId() != repeated.GetRun().GetId() {
		t.Errorf("The finished task names the build %s and the run %s, want %s and %s.",
			done.GetCommit(), done.GetTestRunId(), after, repeated.GetRun().GetId())
	}
	if !slices.Equal(done.GetReviewTaskIds(), []string{failed.GetId(), passed.GetId()}) || len(board.tasks(t, project)) != 3 {
		t.Errorf("The project has %d tasks and the reviews %v, want one task with its two reviews.", len(board.tasks(t, project)), done.GetReviewTaskIds())
	}
	repairs := 0
	for _, prompt := range board.prompts(t, start) {
		repairs += strings.Count(prompt, "asks for changes")
	}
	if repairs != 1 {
		t.Errorf("The builder received %d repairs, want one.", repairs)
	}
	openProject(t, f.server.URL, "follow", "/p/"+project+"/status/result", statement,
		"LGTM_SCREEN_TASK=/p/"+project+"/sprint/"+sprintID+"/tasks/"+taskID, "LGTM_SCREEN_REVIEWS=/p/"+project+"/status/review", "LGTM_SCREEN_SEEN="+observed, "LGTM_SCREEN_BUILD="+after)
}

func openProject(t *testing.T, serverURL, action, path, statement string, more ...string) {
	t.Helper()
	runPairedBrowser(t, serverURL, action, followScreenScript,
		append(more, "LGTM_SCREEN_ACTION="+action, "LGTM_SCREEN_PATH="+path, "LGTM_SCREEN_STATEMENT="+statement)...)
}

// measureScreenScript prints the right edge of Save in a window that is 360 pixels wide.
const measureScreenScript = `
import { pathToFileURL } from 'node:url';
import { chromium } from '@playwright/test';
const browser = await chromium.launch();
try {
  const page = await browser.newPage({ viewport: { width: 360, height: 640 } });
  await page.goto(pathToFileURL(process.env.LGTM_SCREEN).href);
  const box = await page.getByRole('button', { name: 'Save' }).boundingBox();
  console.log(box.x + box.width);
} finally {
  await browser.close();
}
`

const followScreenScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/client/ui/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/client/ui/e2e/real-server/support.ts';

const { LGTM_POOL_URL, LGTM_SCREEN_ACTION, LGTM_SCREEN_PATH, LGTM_SCREEN_STATEMENT, LGTM_SCREEN_TASK, LGTM_SCREEN_REVIEWS,
  LGTM_SCREEN_SEEN, LGTM_SCREEN_BUILD } = process.env;
const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const page = await browser.newPage({ baseURL: LGTM_POOL_URL, viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(20_000);
  const check = expect.configure({ timeout: 20_000 });
  await signIn(page);
  await page.goto('/#' + LGTM_SCREEN_PATH);
  const statement = page.locator('.mc-st').filter({ hasText: LGTM_SCREEN_STATEMENT });
  await check(statement).toBeVisible();
  if (LGTM_SCREEN_ACTION === 'agree') {
    await page.getByRole('button', { name: /^Agree/ }).click();
    await check(page.locator('.mc-doc-head .badge')).toHaveText('Agreed');
  } else {
    await page.goto('/#' + LGTM_SCREEN_REVIEWS);
    const reviews = page.getByRole('table', { name: 'Task reviews', ...exact }).getByRole('row');
    await check(reviews.filter({ hasText: 'Changes' })).toHaveCount(1);
    await check(reviews.filter({ hasText: 'Pass' })).toHaveCount(1);
    await page.goto('/#' + LGTM_SCREEN_TASK);
    const task = page.getByRole('article', { name: 'Save button', ...exact });
    await check(task).toContainText(LGTM_SCREEN_BUILD);
    // The failed review in the history opens what the reviewer saw.
    const history = task.getByRole('list', { name: 'History', ...exact }).getByRole('listitem');
    await history.filter({ hasText: 'asked for changes' }).getByRole('link', { name: 'Review 1.2', ...exact }).click();
    await check(page.getByRole('article', { name: 'Review 1.1', ...exact })).toContainText(LGTM_SCREEN_SEEN);
  }
} catch (error) {
  for (const open of browser?.contexts().flatMap((context) => context.pages()) ?? []) {
    console.error('page at failure:', open.url(), (await open.locator('main').innerText().catch(() => '')).slice(0, 4000));
  }
  throw error;
} finally {
  await browser?.close();
  await closeBridge();
}
`
