package graph

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The tasks of the shop's recent work. The queue task changed two files and a private file. The
// secret task changed only the private file, so a page and a JSON export leave it out, and docs/README.md changed
// in a commit of no task.
var (
	queueCommit  = strings.Repeat("7c", 20)
	secretCommit = strings.Repeat("5d", 20)
	queueTask    = Work{
		TaskID: "task-queue-7f3e", Label: "41.7", Title: "Show the order queue",
		Asked: "The page shows the queue of open orders.", Done: "The orders runner reads the queue.", Commits: []string{queueCommit},
	}
	secretTask = Work{
		TaskID: "task-secret-9a1c", Label: "41.8", Title: "Rotate the shop keys",
		Asked: "The keys are rotated.", Done: "The settings hold new keys.", Commits: []string{secretCommit},
	}
)

// The notes that the agent wrote for the two cards of the queue task, one of its own for each.
var (
	storeNote  = "Now keeps the open orders in arrival order, so that the page can show them as a queue."
	runnerNote = "Asks the server for the open orders in their order, which the queue on the page needed."
)

// workGraph builds the shop after a scan that follows the one before it, with the recent work of
// the two tasks and the agent's notes of the queue task's two cards. A change may adjust the tasks
// first.
func workGraph(t *testing.T, tasks ...Work) *Graph {
	t.Helper()
	return workGraphWithNotes(t, []ChangeNote{
		{Item: "f:server/orders/store.go", TaskID: queueTask.TaskID, Note: storeNote},
		{Item: "f:web/src/api/client.ts", TaskID: queueTask.TaskID, Note: runnerNote},
	}, tasks...)
}

// workGraphWithNotes is workGraph with other saved notes.
func workGraphWithNotes(t *testing.T, notes []ChangeNote, tasks ...Work) *Graph {
	t.Helper()
	if len(tasks) == 0 {
		tasks = []Work{queueTask, secretTask}
	}
	previous := shopScan()
	previous.Revision = strings.Repeat("e", 40)
	scan := shopScan()
	for _, f := range scan.GetFiles() {
		switch f.GetPath() {
		case "server/orders/store.go", "web/src/api/client.ts", "docs/README.md", ".env":
			f.Hash = "h-changed"
		}
	}
	scan.CommitsSince = previous.GetRevision()
	scan.Commits = []*linkv1.ArchitectureScanCommit{
		{Hash: secretCommit, Paths: []string{".env"}},
		{Hash: queueCommit, Paths: []string{"server/orders/store.go", "web/src/api/client.ts", ".env"}},
		{Hash: strings.Repeat("3b", 20), Paths: []string{"docs/README.md"}},
	}
	g, err := Build(Input{Scan: scan, Plan: shopPlan(), Previous: previous, Work: tasks, Notes: notes})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// exported writes the graph in one format with the chosen parts.
func exported(t *testing.T, g *Graph, format lgtmv1.ArchitectureExportFormat, contents *lgtmv1.ArchitectureExportContents) string {
	t.Helper()
	_, _, raw, err := g.Export(format, contents)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// dataOfPage reads the data of an exported page.
func dataOfPage(t *testing.T, page string) pageData {
	t.Helper()
	const open = `<script type="application/json" id="architecture-data">`
	at := strings.Index(page, open)
	end := strings.Index(page[at+len(open):], "</script>")
	if at < 0 || end < 0 {
		t.Fatal("the page holds no data")
	}
	var data pageData
	if err := json.Unmarshal([]byte(page[at+len(open):at+len(open)+end]), &data); err != nil {
		t.Fatalf("the data of the page does not parse: %v", err)
	}
	return data
}

// jsonExport reads an exported JSON document into its lists.
type jsonExport struct {
	Items         []exportItem      `json:"items"`
	RecentChanges []json.RawMessage `json:"recent_changes"`
	RecentWork    []struct {
		TaskID  string   `json:"task_id"`
		Label   string   `json:"label"`
		Title   string   `json:"title"`
		Asked   string   `json:"asked"`
		Done    string   `json:"done"`
		Commits []string `json:"commits"`
		Changes uint32   `json:"changes"`
	} `json:"recent_work"`
}

func parseExport(t *testing.T, raw string) jsonExport {
	t.Helper()
	var out jsonExport
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("the JSON export does not parse: %v", err)
	}
	return out
}

// TestExportsCarryTheRecentWorkGroupedByTask checks that a page and a JSON export with the recent
// work hold the grouping of the board: each task with its label, title, what was asked for and what
// was done, its changed files, the other changes, and the change note of each card.
func TestExportsCarryTheRecentWorkGroupedByTask(t *testing.T) {
	t.Parallel()
	g := workGraph(t)
	recent := &lgtmv1.ArchitectureExportContents{RecentWork: true}

	page := exported(t, g, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML, recent)
	data := dataOfPage(t, page)
	if !data.Contents.Recent {
		t.Fatal("the page says that it holds no recent work")
	}
	// The secret task changed only a private file, so the page leaves it out.
	want := []pageWork{{ID: queueTask.TaskID, Label: "41.7", Title: queueTask.Title, Asked: queueTask.Asked, Done: queueTask.Done}}
	if len(data.Work) != 1 || data.Work[0] != want[0] {
		t.Fatalf("the tasks of the page = %+v, want %+v", data.Work, want)
	}
	changes := map[string]int{}
	for _, c := range data.Changes {
		changes[c.Path] = c.Work
		if c.Item < 0 || data.Items[c.Item].Path != c.Path {
			t.Errorf("the change of %s names item %d", c.Path, c.Item)
		}
	}
	if len(changes) != 3 || changes["server/orders/store.go"] != 1 || changes["web/src/api/client.ts"] != 1 || changes["docs/README.md"] != 0 {
		t.Errorf("the changes of the page and their tasks = %v", changes)
	}
	notes, texts := map[string]int{}, map[string]string{}
	for _, it := range data.Items {
		if it.Work > 0 {
			notes[it.ID], texts[it.ID] = it.Work, it.Note
		}
		if it.Note != "" && it.Work == 0 {
			t.Errorf("the card %s carries a note without a task", it.ID)
		}
	}
	// Each card carries its own change note, the distinct note that the agent wrote for it.
	for id, want := range map[string]string{"f:server/orders/store.go": storeNote, "f:web/src/api/client.ts": runnerNote} {
		if notes[id] != 1 || texts[id] != want || g.card(g.byID[id]).GetChangeNote() != want {
			t.Errorf("the card %s carries task %d with the note %q, want 1 and %q", id, notes[id], texts[id], want)
		}
	}
	if notes["f:docs/README.md"] != 0 || notes["f:server/orders/handler.go"] != 0 {
		t.Errorf("a card that no task changed carries a note: %v", notes)
	}
	for _, private := range []string{".env", secretTask.TaskID, secretTask.Title} {
		if strings.Contains(page, private) {
			t.Errorf("the page holds %q", private)
		}
	}

	raw := exported(t, g, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON, recent)
	doc := parseExport(t, raw)
	// The secret task changed only a private file, so the JSON export leaves it out, as the page
	// does, and names it nowhere.
	if len(doc.RecentWork) != 1 {
		t.Fatalf("the JSON export names %d tasks, want only the queue task", len(doc.RecentWork))
	}
	for _, private := range []string{secretTask.TaskID, secretTask.Title} {
		if strings.Contains(raw, private) {
			t.Errorf("the JSON export holds %q of the task that changed only a private file", private)
		}
	}
	queue := doc.RecentWork[0]
	if queue.TaskID != queueTask.TaskID || queue.Label != "41.7" || queue.Title != queueTask.Title || queue.Asked != queueTask.Asked ||
		queue.Done != queueTask.Done || len(queue.Commits) != 1 || queue.Commits[0] != queueCommit || queue.Changes != 2 {
		t.Errorf("the queue task of the JSON export = %+v", queue)
	}
	tasks, changeNotes := map[string]string{}, map[string]string{}
	for _, raw := range doc.RecentChanges {
		var c struct {
			Path   string `json:"path"`
			TaskID string `json:"task_id"`
			Note   string `json:"note"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		tasks[c.Path], changeNotes[c.Path] = c.TaskID, c.Note
	}
	if changeNotes["server/orders/store.go"] != storeNote || changeNotes["web/src/api/client.ts"] != runnerNote || changeNotes["docs/README.md"] != "" {
		t.Errorf("the notes of the changes in the JSON export = %v", changeNotes)
	}
	if tasks["server/orders/store.go"] != queueTask.TaskID || tasks["web/src/api/client.ts"] != queueTask.TaskID || tasks["docs/README.md"] != "" {
		t.Errorf("the tasks of the changes in the JSON export = %v", tasks)
	}
	for _, it := range doc.Items {
		if it.ID == "f:server/orders/store.go" && (it.ChangeNote != storeNote || it.ChangeTaskID != queueTask.TaskID) {
			t.Errorf("the item of the store has the change note %q of %q", it.ChangeNote, it.ChangeTaskID)
		}
		if it.ID == "f:web/src/api/client.ts" && (it.ChangeNote != runnerNote || it.ChangeTaskID != queueTask.TaskID) {
			t.Errorf("the item of the store has the change note %q of %q", it.ChangeNote, it.ChangeTaskID)
		}
		if it.ID == "f:docs/README.md" && (it.ChangeNote != "" || it.ChangeTaskID != "") {
			t.Errorf("the item of the readme has a change note %q", it.ChangeNote)
		}
	}
}

// TestExportsWithoutRecentWorkNameNoTask is the negative fixture: a page or a JSON export without
// the recent work holds no word of a task anywhere in the file, whatever else it holds.
func TestExportsWithoutRecentWorkNameNoTask(t *testing.T) {
	t.Parallel()
	g := workGraph(t)
	words := []string{}
	for _, w := range []Work{queueTask, secretTask} {
		words = append(words, w.TaskID, `"`+w.Label+`"`, w.Title, w.Asked, w.Done)
		words = append(words, w.Commits...)
	}
	words = append(words, storeNote, runnerNote)
	for name, contents := range map[string]*lgtmv1.ArchitectureExportContents{
		"no contents":             nil,
		"every part but the work": {Flows: true, Notes: true, Health: true},
	} {
		for _, format := range []lgtmv1.ArchitectureExportFormat{lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON} {
			out := exported(t, g, format, contents)
			for _, word := range words {
				if strings.Contains(out, word) {
					t.Errorf("%s, %s: the export holds %q", name, format, word)
				}
			}
			if strings.Contains(out, `"task_id"`) || strings.Contains(out, `"change_note"`) || strings.Contains(out, `"change_task_id"`) {
				t.Errorf("%s, %s: the export has a field of a task", name, format)
			}
			if format == lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML {
				data := dataOfPage(t, out)
				if len(data.Work) != 0 || len(data.Changes) != 0 || data.Contents.Recent {
					t.Errorf("%s: the page holds recent work: %+v", name, data.Work)
				}
				for _, it := range data.Items {
					if it.Work != 0 {
						t.Errorf("%s: the card %s carries task %d", name, it.ID, it.Work)
					}
				}
			} else if doc := parseExport(t, out); len(doc.RecentWork) != 0 || len(doc.RecentChanges) == 0 {
				t.Errorf("%s: the JSON export lists %d tasks and %d changes, want 0 and the changes", name, len(doc.RecentWork), len(doc.RecentChanges))
			}
		}
	}
	// With the recent work, the words of the queue task are there, so the search above can find
	// them. The secret task changed only a private file, so it stays out of both formats even then.
	shown := []string{queueTask.TaskID, `"` + queueTask.Label + `"`, queueTask.Title, queueTask.Asked, queueTask.Done, storeNote, runnerNote}
	shown = append(shown, queueTask.Commits...)
	hidden := []string{secretTask.TaskID, `"` + secretTask.Label + `"`, secretTask.Title, secretTask.Asked, secretTask.Done}
	hidden = append(hidden, secretTask.Commits...)
	for _, format := range []lgtmv1.ArchitectureExportFormat{lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON} {
		out := exported(t, g, format, &lgtmv1.ArchitectureExportContents{RecentWork: true})
		for _, word := range shown {
			// The page names a task by its title and carries no label in quotes and no commit.
			if format == lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML && (strings.HasPrefix(word, `"`) || slices.Contains(queueTask.Commits, word)) {
				continue
			}
			if !strings.Contains(out, word) {
				t.Errorf("%s with the recent work does not hold %q", format, word)
			}
		}
		for _, word := range hidden {
			if strings.Contains(out, word) {
				t.Errorf("%s with the recent work holds %q of the task that changed only a private file", format, word)
			}
		}
	}
}

// TestATaskSentenceThatNamesAPathOrCodeStaysOutOfAnExport checks the one rule of the sentences of
// a task: a sentence that holds a path of the computer, a link, a long span of code, or anything
// that looks like a pasted line of source or of a chat is left out whole.
func TestATaskSentenceThatNamesAPathOrCodeStaysOutOfAnExport(t *testing.T) {
	t.Parallel()
	kept := []string{
		"The orders runner reads the queue.",
		"Rename `orderStore` to `orders`.",
		"Show the cart and/or the queue on the TCP/IP page.",
		"Return the page when the queue is empty.",
		"Fix the size of web/src/api/client.ts.",
		"Two of 3 files changed, 1/2 of them tests.",
	}
	for _, s := range kept {
		if got := exportSentence(s); got != s {
			t.Errorf("exportSentence(%q) = %q, want it kept", s, got)
		}
	}
	dropped := map[string]string{
		"an absolute path":          "Moved the binary to /srv/shop/bin.",
		"a route":                   "Add the handler of /api/orders.",
		"a home path with a tilde":  "Read the notes in ~/shop.",
		"a home path of Linux":      "Changed the file under /home/someone/shop.",
		"a home path of macOS":      "Changed the file under /Users/someone/shop.",
		"a home path in a word":     "The path was build=/home/someone/out.",
		"a drive path of Windows":   `Moved it to C:\Users\someone\shop.`,
		"a drive path with a slash": "Moved it to D:/work/shop.",
		"a network share":           `Copied it to \\fileserver\shop.`,
		"a file link":               "Opened file:///tmp/orders.txt for the check.",
		"a short file link":         "See file:notes.txt.",
		"a web link":                "See https://example.com/orders.",
		"a fenced block":            "Ran ```go test``` again.",
		"a long span in backticks":  "Ran `go test -count=1 ./src/server/internal/architecture/...` again.",
		"code in backticks":         "Use `x := y` here.",
		"a line of Go":              "x := load(path)",
		"a call and a brace":        "if (ready) { start(); }",
		"a statement":               "store.Save(order); was missing.",
		"a keyword at the start":    "func main() {",
		"a return statement":        "return nil",
		"a tag":                     "Wrote <script>alert(1)</script> into the page.",
		"a shell prompt":            "$ rm -rf build",
		"a speaker":                 "User: please fix the queue",
		"a speaker after a stop":    "Done. Assistant: here is the plan",
		"the owner speaking":        "Owner: ship it.",
		"a time stamp":              "[12:04] fix it",
		"a date stamp":              "[2026-12-01 10:00] it broke",
	}
	for name, s := range dropped {
		if got := exportSentence(s); got != "" {
			t.Errorf("%s: exportSentence(%q) = %q, want it left out", name, s, got)
		}
	}

	// A summary that holds a home path and a line of code reaches neither the page nor the JSON
	// export, and neither does a note that names a home path.
	leaky := queueTask
	leaky.Title = "Fix the loader in /home/someone/shop"
	leaky.Asked = "Claude: make the queue work"
	leaky.Done = "store.Save(order); was missing."
	g := workGraphWithNotes(t, []ChangeNote{{Item: "f:server/orders/store.go", TaskID: queueTask.TaskID, Note: "Reads the queue that /home/someone/shop keeps for the page."}}, leaky)
	recent := &lgtmv1.ArchitectureExportContents{RecentWork: true}
	page := exported(t, g, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML, recent)
	doc := exported(t, g, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON, recent)
	for _, out := range []string{page, doc} {
		for _, word := range []string{"/home/someone", "Fix the loader", "make the queue work", "store.Save", "was missing"} {
			if strings.Contains(out, word) {
				t.Errorf("an export holds %q", word)
			}
		}
	}
	data := dataOfPage(t, page)
	if len(data.Work) != 1 || data.Work[0] != (pageWork{ID: leaky.TaskID, Label: leaky.Label}) {
		t.Errorf("the task of the page = %+v, want its id and label only", data.Work)
	}
	if work := parseExport(t, doc).RecentWork; len(work) != 1 || work[0].Label != "41.7" || work[0].Title != "" || work[0].Asked != "" || work[0].Done != "" {
		t.Errorf("the task of the JSON export = %+v, want its label only", work)
	}
	// An empty sentence and an empty change note stay out of the files, and nothing takes their place.
	if !strings.Contains(page, `"work":[{"id":"task-queue-7f3e","l":"41.7"}]`) {
		t.Error("the page writes an empty sentence of the task")
	}
	for _, line := range strings.Split(doc, "\n") {
		if strings.Contains(line, `"task_id":"task-queue-7f3e","label"`) && (strings.Contains(line, `"title"`) || strings.Contains(line, `"asked"`) || strings.Contains(line, `"done"`)) {
			t.Errorf("the JSON export writes an empty sentence of the task: %s", line)
		}
	}
	if strings.Contains(doc, `"change_note"`) || strings.Contains(page, `"cn"`) {
		t.Error("an export writes an empty change note")
	}
	for _, it := range data.Items {
		if it.Note != "" {
			t.Errorf("the card %s carries the note %q", it.ID, it.Note)
		}
	}
	// The private file stays out of the page as before, also as a changed file of a task.
	if strings.Contains(page, ".env") {
		t.Error("the page names the private file")
	}
}
