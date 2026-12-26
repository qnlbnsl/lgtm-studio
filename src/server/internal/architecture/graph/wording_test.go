package graph

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// worded is one description for the wording check, with the names that its item has.
type worded struct{ item, names, label, summary string }

// refusals puts all descriptions into one map and returns the items that the check refuses.
func refusals(list []worded) (refused []string, first string) {
	w := NewWording()
	for _, d := range list {
		names := map[string]bool{}
		for _, name := range strings.Fields(d.names) {
			names[name] = true
		}
		w.Put(DescriptionTarget{Item: d.item, names: names}, d.label, d.summary, "")
	}
	for _, d := range list {
		if reason := w.Refuse(d.item); reason != "" {
			refused = append(refused, d.item)
			first = nonBlank(first, reason)
		}
	}
	return refused, first
}

func nonBlank(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// TestFillInTextsAreRefused refuses texts in which only the names differ, in three patterns that the
// check does not know, and says what to do instead.
func TestFillInTextsAreRefused(t *testing.T) {
	t.Parallel()
	names := strings.Fields("invoice coupon parcel refund basket voucher pallet receipt")
	for name, pattern := range map[string][2]string{
		"the name in the middle": {"%s helpers", "Coordinates %s behavior needed for organized project work."},
		"the name at the end":    {"The %s part", "Applies the request of a caller concerning the %s."},
		"two sentences":          {"%s view", "Shows the %s to people. Components integrate this view with the surrounding workspace of the product."},
	} {
		var list []worded
		for _, n := range names {
			list = append(list, worded{"f:" + n + ".go", n, fmt.Sprintf(pattern[0], n), fmt.Sprintf(pattern[1], n)})
		}
		refused, reason := refusals(list)
		if len(refused) != len(list) {
			t.Errorf("%s: %d of %d were refused", name, len(refused), len(list))
		}
		if !strings.Contains(reason, "at least 6 other items") || !strings.Contains(reason, "architecture_read_source") || !strings.Contains(reason, "without a name and a sentence") {
			t.Errorf("%s: the refusal does not say what to do: %s", name, reason)
		}
	}
	// The same name in many descriptions is a pattern too. It refuses nothing, because the sentences
	// say something of their own.
	var list []worded
	for i, n := range strings.Fields("invoice coupon parcel refund basket voucher pallet receipt stamp order crate rebate sample") {
		_, summary := distinctText(i)
		list = append(list, worded{"f:" + n + ".go", n, "Build process of " + n, summary})
	}
	if refused, reason := refusals(list); len(refused) != 0 {
		t.Errorf("%d of %d sentences were refused for their names: %s", len(refused), len(list), reason)
	}
	w := NewWording()
	for _, d := range list {
		w.Put(DescriptionTarget{Item: d.item, names: map[string]bool{d.names: true}}, d.label, d.summary, "")
	}
	for _, d := range list {
		if w.CommonName(d.item) == "" {
			t.Errorf("the name %q is not common", d.label)
		}
	}
}

// TestHonestDescriptionsOfSimilarFilesAreAccepted accepts several migrations, several watches and
// several screens whose sentences open alike and then say what each of them does.
func TestHonestDescriptionsOfSimilarFilesAreAccepted(t *testing.T) {
	t.Parallel()
	list := []worded{
		{"f:m/0001.sql", "0001 accounts", "Account tables", "Creates the tables that hold accounts and their sign-ins."},
		{"f:m/0002.sql", "0002 sessions", "Session table", "Creates the table that holds open browser sessions until they expire."},
		{"f:m/0003.sql", "0003 usage", "Usage history", "Creates the table that holds how many tokens each turn used and what it cost."},
		{"f:m/0004.sql", "0004 tasks", "Task order", "Adds the position of a task inside its sprint, so that the board keeps the order that a person dragged."},
		{"f:m/0005.sql", "0005 agents", "Lost agents", "Adds a mark for agents whose machine went away, which the restart screen lists."},
		{"f:m/0006.sql", "0006 reviews", "Review findings", "Creates the table that holds what a reviewer objected to in a pull request."},
		{"f:m/0007.sql", "0007 secrets", "Encrypted keys", "Moves the keys of a repository out of its settings into an encrypted column."},
		{"f:m/0008.sql", "0008 previews", "Preview ports", "Adds the port that a running preview answers on, one for each branch."},
		{"f:w/tasks.go", "tasks watch", "Live board", "Sends the browser every change of the tasks in a project while the board is open."},
		{"f:w/agents.go", "agents watch", "Live agent states", "Sends the browser every change of an agent's state, so that a stopped agent turns grey at once."},
		{"f:w/usage.go", "usage watch", "Live spending", "Sends the browser the new totals each time a turn ends."},
		{"f:w/chat.go", "chat watch", "Live messages", "Sends the browser each word of an answer while the model still writes it."},
		{"f:w/machines.go", "machines watch", "Live machines", "Sends the browser every machine that connects or goes away."},
		{"f:w/repos.go", "repos watch", "Live repositories", "Sends the browser the new head commit after each push."},
		{"f:w/reviews.go", "reviews watch", "Live reviews", "Sends the browser a finding as soon as a reviewer saves it."},
		{"f:w/runs.go", "runs watch", "Live checks", "Sends the browser the output of a check line by line."},
	}
	if refused, reason := refusals(list); len(refused) > 0 {
		t.Fatalf("honest descriptions were refused: %q, %s", refused, reason)
	}
	// Numbers that carry the meaning keep policies apart, and explanations may share a name.
	var policies, live []worded
	for i, n := range strings.Fields("invoices sessions drafts exports invitations previews recordings") {
		policies = append(policies, worded{"f:p/" + n + ".go", n, n + " retention",
			fmt.Sprintf("Deletes expired %s after %d days and keeps their audit records for %d years.", n, 3+i*7, i+1)})
	}
	if refused, reason := refusals(policies); len(refused) > 0 {
		t.Fatalf("%d retention policies were refused: %s", len(refused), reason)
	}
	for i := range 13 {
		_, summary := distinctText(i)
		live = append(live, worded{fmt.Sprintf("f:live/%c.go", 'a'+i), "", "Live updates", summary})
	}
	if refused, reason := refusals(live); len(refused) > 0 {
		t.Fatalf("%d explanations with one name were refused: %s", len(refused), reason)
	}
	// The number of the item itself says nothing.
	var numbered []worded
	for i := range 8 {
		n := fmt.Sprintf("%04d", i+1)
		numbered = append(numbered, worded{"f:m/" + n + ".sql", n, "Change " + n, "Applies step " + n + " to the stored records of the product."})
	}
	if refused, _ := refusals(numbered); len(refused) != len(numbered) {
		t.Fatalf("%d of %d numbered fill-in texts were refused", len(refused), len(numbered))
	}
	// A few files of one kind may even share most of a sentence.
	var alike []worded
	for _, n := range strings.Fields("dark light sepia contrast print forest") {
		alike = append(alike, worded{"f:" + n + ".css", n, n + " theme", "Sets the colors of the " + n + " theme for every screen."})
	}
	if refused, reason := refusals(alike); len(refused) > 0 {
		t.Fatalf("six themes were refused: %s", reason)
	}
}

// bigScan has areas of code with the facts that make some files important.
func bigScan() (*linkv1.ArchitectureScan, *lgtmv1.ArchitecturePlan) {
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-big",
		Processes: []*linkv1.ArchitectureScanProcess{{Id: "server", Name: "Server", Kind: "server", EntryPath: "api/main.go", Folder: "."}}}
	plan := &lgtmv1.ArchitecturePlan{Name: "Big", Summary: "A large product."}
	add := func(path string) *linkv1.ArchitectureScanFile {
		f := scanFile(path, catCode, "go", "server", 30)
		f.Doc = "Comment of " + path + "."
		scan.Files = append(scan.Files, f)
		return f
	}
	for _, area := range []struct {
		name string
		n    int
	}{{"api", 200}, {"pages", 200}, {"tools", 300}, {"tiny", 3}} {
		plan.Areas = append(plan.Areas, &lgtmv1.ArchitecturePlanArea{Id: area.name, Label: "Area " + area.name,
			Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE, Summary: "Holds the " + area.name + " of the product.", Paths: []string{area.name + "/**"}})
		for i := range area.n {
			add(fmt.Sprintf("%s/f%03d.go", area.name, i))
		}
	}
	add("api/main.go")
	for i := range 60 {
		scan.Screens = append(scan.Screens, &linkv1.ArchitectureScanScreen{Path: fmt.Sprintf("pages/f%03d.go", 100+i)})
	}
	for i := range 40 {
		path := fmt.Sprintf("api/f%03d.go", 150+i)
		scan.Endpoints = append(scan.Endpoints,
			&linkv1.ArchitectureScanEndpoint{Id: fmt.Sprintf("GET /r%d", i), Kind: epHTTP, Method: "GET", Address: fmt.Sprintf("/r%d", i), Path: path, Line: 3},
			&linkv1.ArchitectureScanEndpoint{Id: fmt.Sprintf("message M%d", i), Kind: epMessage, Address: fmt.Sprintf("M%d", i), Path: path, Line: 9})
	}
	// tools/f299.go is used by many files.
	for i := range 12 {
		f := scan.Files[i]
		f.References = append(f.References, scanReference(0, 4, "tools/f299.go", "Clean"))
	}
	return scan, plan
}

func buildBig(t *testing.T, descriptions []Description) *Graph {
	t.Helper()
	scan, plan := bigScan()
	g, err := Build(Input{ID: "g", RepositoryID: "r", Scan: scan, Plan: plan, AgentReviewed: true, Descriptions: descriptions})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func requiredPaths(g *Graph) []string {
	var out []string
	for at := range g.required {
		out = append(out, g.n[at].id)
	}
	slices.Sort(out)
	return out
}

// TestOnlyImportantItemsNeedADescription checks the rule on a large map: the bound, the files where
// something starts, the files that answer, the much used file, a share for every area, no contract
// message, and nothing but the comment of the code for every other item.
func TestOnlyImportantItemsNeedADescription(t *testing.T) {
	t.Parallel()
	g := buildBig(t, nil)
	required := requiredPaths(g)
	if len(required) > maxRequired {
		t.Fatalf("%d descriptions are required, want at most %d", len(required), maxRequired)
	}
	per := map[string]int{}
	for _, id := range required {
		if strings.Contains(id, "message ") {
			t.Errorf("the contract message %s needs a description", id)
		}
		per[strings.Split(strings.TrimPrefix(id, "f:"), "/")[0]]++
	}
	want := []string{"f:api/main.go", "f:tools/f299.go", "f:tiny/f000.go", "f:tiny/f001.go", "f:tiny/f002.go"}
	for i := range 60 {
		want = append(want, fmt.Sprintf("f:pages/f%03d.go", 100+i))
	}
	for i := range 40 {
		want = append(want, fmt.Sprintf("f:api/f%03d.go", 150+i))
	}
	for _, id := range want {
		if !slices.Contains(required, id) {
			t.Errorf("%s needs no description", id)
		}
	}
	if per["tools"] != areaFloor || per["pages"] != 60 {
		t.Errorf("the areas have %v, want %d in tools and 60 in pages", per, areaFloor)
	}
	// An item that is not important shows the comment of its code and is not asked for.
	target, ok := g.DescriptionTarget("tools/f010.go")
	if !ok || target.Required {
		t.Fatalf("a helper needs a description: %+v", target)
	}
	if n := g.n[g.resolve("tools/f010.go")]; n.summary != "Comment of tools/f010.go." || n.by == byAgent {
		t.Fatalf("a helper shows %q by %v", n.summary, n.by)
	}
	pending, total := g.PendingDescriptions(1<<20, nil)
	if total != len(required) || len(pending) != total {
		t.Fatalf("%d items are pending, want the %d required ones", total, len(required))
	}
	if some, n := g.PendingDescriptions(0, []string{"f:api/main.go", "f:tools/f010.go"}); n != 1 || len(some) != 0 {
		t.Fatalf("a share of two items has %d missing, want 1", n)
	}
	// A small map needs all of its code, without the messages.
	small := buildShop(t, shopScan(), nil)
	messages := 0
	for at, n := range small.n {
		if n.kind == kindEndpoint && small.scan.GetEndpoints()[n.ref].GetKind() == epMessage {
			messages++
			if small.required[int32(at)] {
				t.Errorf("the message %s needs a description", n.id)
			}
		}
	}
	if messages == 0 {
		t.Fatal("the shop has no message")
	}
	for _, c := range (&builder{g: small, scan: small.scan}).candidates() {
		if !small.required[c.at] {
			t.Errorf("%s of a small map needs no description", small.n[c.at].id)
		}
	}
}

// TestTheChoiceStaysWhileTheAgentWorks describes a part, then all, and finds the same choice.
func TestTheChoiceStaysWhileTheAgentWorks(t *testing.T) {
	t.Parallel()
	g := buildBig(t, nil)
	before := requiredPaths(g)
	all := describeAll(g)
	if after := requiredPaths(buildBig(t, all[:len(all)/2])); !slices.Equal(before, after) {
		t.Fatal("the choice changed when half of the items were described")
	}
	// An item that has a description keeps its place before an equal one that has none.
	helper, _ := g.DescriptionTarget("tools/f200.go")
	label, summary := distinctText(7)
	kept := buildBig(t, []Description{{Item: helper.Item, Fingerprint: helper.Fingerprint, Label: label, Summary: summary}})
	if helper.Required || !slices.Contains(requiredPaths(kept), "f:tools/f200.go") {
		t.Fatal("the described helper lost its place to one without a description")
	}
	done := buildBig(t, all)
	if n, required, _ := done.DescriptionProgress(); n != required || required != len(before) {
		t.Fatalf("%d of %d are described, want all %d", n, required, len(before))
	}
	if c := done.Completion(); !c.Complete() {
		t.Fatalf("the described map is not complete: %q", c.Reasons())
	}
}

// TestSavedFillerNeitherShowsNorCounts drops the fill-in texts that an earlier agent saved, shows the
// comment of the code in their place, and asks for them again with the reason.
func TestSavedFillerNeitherShowsNorCounts(t *testing.T) {
	t.Parallel()
	g := buildBig(t, nil)
	var saved []Description
	for i := 100; i < 130; i++ {
		target, _ := g.DescriptionTarget(fmt.Sprintf("pages/f%03d.go", i))
		word := strings.Repeat(string(rune('a'+i%26)), 5)
		saved = append(saved, Description{Item: target.Item, Fingerprint: target.Fingerprint, Label: "The " + word,
			Summary: "Coordinates " + word + " behavior needed for organized project work."})
	}
	g = buildBig(t, saved)
	if done, _, _ := g.DescriptionProgress(); done != 0 {
		t.Fatalf("%d fill-in texts count", done)
	}
	if n := g.n[g.resolve("pages/f100.go")]; n.summary != "Comment of pages/f100.go." {
		t.Fatalf("the card shows %q", n.summary)
	}
	pending, _ := g.PendingDescriptions(1<<20, []string{"f:pages/f100.go"})
	if len(pending) != 1 || !strings.Contains(strings.Join(pending[0].Facts, " "), "its last description did not count") {
		t.Fatalf("the agent is not told why it is asked again: %+v", pending)
	}
}

// TestARefusalStaysUntilTheTextIsReplaced keeps six fill-in texts refused after the seventh one was
// replaced, although six alone would be too few to be found.
func TestARefusalStaysUntilTheTextIsReplaced(t *testing.T) {
	t.Parallel()
	g := buildBig(t, nil)
	var saved []Description
	for i, word := range strings.Fields("invoice coupon parcel refund basket voucher pallet") {
		target, _ := g.DescriptionTarget(fmt.Sprintf("pages/f%03d.go", 100+i))
		saved = append(saved, Description{Item: target.Item, Fingerprint: target.Fingerprint, Label: "The " + word,
			Summary: "Coordinates " + word + " behavior needed for organized project work."})
	}
	refused := buildBig(t, saved).Refused()
	if len(refused) != len(saved) {
		t.Fatalf("%d of %d fill-in texts were refused", len(refused), len(saved))
	}
	label, summary := distinctText(3)
	refused[0].Label, refused[0].Summary, refused[0].Refused = label, summary, ""
	g = buildBig(t, refused)
	if done, _, _ := g.DescriptionProgress(); done != 1 || len(g.Refused()) != 0 {
		t.Fatalf("%d descriptions count after one was replaced, want 1", done)
	}
}

// TestALeftItemIsAskedForAgainWhenItsContentChanges ignores that the signature stayed the same.
func TestALeftItemIsAskedForAgainWhenItsContentChanges(t *testing.T) {
	t.Parallel()
	target, _ := buildBig(t, nil).DescriptionTarget("pages/f100.go")
	for fingerprint, want := range map[string]int{target.Fingerprint: 0, "before": 1} {
		g := buildBig(t, []Description{{Item: target.Item, Fingerprint: fingerprint, Signature: target.Signature}})
		if _, missing := g.PendingDescriptions(0, []string{target.Item}); missing != want {
			t.Errorf("the item left out as %q is missing %d times, want %d", fingerprint, missing, want)
		}
	}
}

// TestASmallMapIsNotCompleteWithoutDescriptions allows one in ten, and nothing below ten items.
func TestASmallMapIsNotCompleteWithoutDescriptions(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		required, left int
		want           bool
	}{{0, 0, true}, {0, 1, false}, {8, 1, false}, {9, 1, true}, {18, 2, true}, {17, 2, false}} {
		if got := (Completion{Required: c.required, LeftOut: c.left}).leftFew(); got != c.want {
			t.Errorf("%d left of %d items are few: %v", c.left, c.required+c.left, got)
		}
	}
}

// TestLeftItemsKeepAMapCompleteOnlyWhenTheyAreFew counts the items that an agent left out.
func TestLeftItemsKeepAMapCompleteOnlyWhenTheyAreFew(t *testing.T) {
	t.Parallel()
	all := describeAll(buildBig(t, nil))
	leave := func(n int) Completion {
		saved := slices.Clone(all)
		for i := range n {
			saved[i].Label, saved[i].Summary = "", ""
		}
		return buildBig(t, saved).Completion()
	}
	limit := len(all) / 10
	if c := leave(limit); !c.Complete() || c.LeftOut != limit || c.Required != len(all)-limit {
		t.Fatalf("%d of %d left items keep the map partial: %+v", limit, len(all), c)
	}
	c := leave(limit + 1)
	want := fmt.Sprintf("The agent left %d of %d important files and routes without a description.", limit+1, len(all))
	if c.Complete() || !slices.Contains(c.Reasons(), want) {
		t.Fatalf("the reasons are %q, want %q", c.Reasons(), want)
	}
}
