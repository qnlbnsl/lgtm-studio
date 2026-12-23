package graph

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The exported page is one HTML file that opens in any browser without a network. The shell, the
// style and the small script of the viewer are in the folder offline. The mock server reads the
// same three files, so the page of the mock and the page of the server behave the same.
//
// The data of the page is one JSON document inside a script element of the type
// application/json, which a browser never runs. encoding/json writes <, > and & as escapes, so
// the data cannot close that element. The policy of the page allows only its own script and its
// own style, by their hashes, so the page cannot load anything from a network.
//
// The page holds repository-relative paths, labels, the definitions of files, and the short
// sentences of the graph in plain words and in developer terms. It never holds the runner, the
// checkout, the line text of a source file, or a file that the scan treats as private, and a
// definition of such a file stays out with its file.

//go:embed offline/page.html
var pageShell string

//go:embed offline/viewer.css
var pageStyle string

//go:embed offline/viewer.js
var pageScript string

var pageTemplate = template.Must(template.New("page").Parse(pageShell))

// pageVersion is the version of the shape of the data of the page. Version 2 holds the definitions
// of files, the kind of a definition, a store or an outside service, and the technical sentences.
// The tasks of the recent work were added to version 2 as fields that an older viewer ignores.
const pageVersion = 2

// pageItem is one item of the page. Its position in the list is its number, and parent is the
// number of its parent, or -1 for the system.
type pageItem struct {
	ID      string `json:"id"`
	Kind    string `json:"k"`
	Parent  int    `json:"p"`
	Label   string `json:"l"`
	Summary string `json:"s,omitempty"`
	// Technical is the sentence of the item in developer terms, which the switch for technical
	// detail shows.
	Technical string `json:"t,omitempty"`
	// Detail is the kind of a definition, a store or an outside service, such as function or table.
	Detail  string   `json:"d,omitempty"`
	Path    string   `json:"f,omitempty"`
	Line    uint32   `json:"n,omitempty"`
	Method  string   `json:"m,omitempty"`
	Address string   `json:"a,omitempty"`
	Status  string   `json:"st,omitempty"`
	Process string   `json:"pr,omitempty"`
	Files   uint32   `json:"fc,omitempty"`
	Notes   []string `json:"no,omitempty"`
	// Work is 1 more than the number of the task in the list of work that the card's change note
	// belongs to, and 0 without one. Note is the card's own change note, which passed
	// exportSentence. An empty note stays out.
	Work int    `json:"w,omitempty"`
	Note string `json:"cn,omitempty"`
}

// pageStep is one step of a flow or of the walkthrough of a screen.
type pageStep struct {
	Item     int      `json:"i"`
	Label    string   `json:"l"`
	Note     string   `json:"n,omitempty"`
	Process  string   `json:"p,omitempty"`
	Crosses  bool     `json:"x,omitempty"`
	Kind     string   `json:"k,omitempty"`
	Evidence []string `json:"e,omitempty"`
}

type pageFlow struct {
	Title       string     `json:"t"`
	Description string     `json:"d,omitempty"`
	Steps       []pageStep `json:"steps"`
}

type pageStop struct {
	Item  int    `json:"i"`
	Title string `json:"t"`
	Note  string `json:"n,omitempty"`
}

type pageScreen struct {
	Item  int        `json:"i"`
	Label string     `json:"l"`
	Route string     `json:"r,omitempty"`
	Path  string     `json:"f,omitempty"`
	Walk  []pageStep `json:"w,omitempty"`
}

type pageChange struct {
	Item   int    `json:"i"`
	Path   string `json:"f"`
	Change string `json:"c,omitempty"`
	// Work is 1 more than the number of the task that explains the change, or 0 for the other changes.
	Work int `json:"w,omitempty"`
}

// pageWork is one task of a team that explains recent changes, in the order of the board: the
// task of the newest commit first. Its sentences passed exportSentence.
type pageWork struct {
	ID    string `json:"id"`
	Label string `json:"l"`
	Title string `json:"t,omitempty"`
	Asked string `json:"a,omitempty"`
	Done  string `json:"d,omitempty"`
}

type pageFinding struct {
	Severity uint32   `json:"v"`
	Title    string   `json:"t"`
	Detail   string   `json:"d,omitempty"`
	Items    []int    `json:"items,omitempty"`
	Evidence []string `json:"e,omitempty"`
}

// pageContents says which optional parts the page holds.
type pageContents struct {
	Flows  bool `json:"flows"`
	Notes  bool `json:"notes"`
	Recent bool `json:"recent"`
	Health bool `json:"health"`
}

type pageData struct {
	Version  int          `json:"v"`
	Title    string       `json:"title"`
	Summary  string       `json:"summary,omitempty"`
	Revision string       `json:"revision"`
	Created  string       `json:"created,omitempty"`
	Contents pageContents `json:"contents"`
	Items    []pageItem   `json:"items"`
	// Links are arrays of the numbers of the two items, the kind, the number of single
	// connections, 1 when the link crosses a process boundary, and 1 when it is inferred.
	Links    [][6]any      `json:"links"`
	Tour     []pageStop    `json:"tour"`
	Flows    []pageFlow    `json:"flows"`
	Screens  []pageScreen  `json:"screens"`
	Changes  []pageChange  `json:"changes"`
	Work     []pageWork    `json:"work"`
	Findings []pageFinding `json:"findings"`
}

// pagePolicy is the content security policy of a page: nothing from a network, and only the
// script and the style that the page holds.
func pagePolicy(script, style string) string {
	hash := func(s string) string {
		sum := sha256.Sum256([]byte(s))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	return "default-src 'none'; script-src " + hash(script) + "; style-src " + hash(style) + "; img-src data:; base-uri 'none'; form-action 'none'"
}

// safePath returns a path that the page may hold: a repository-relative path of a file that is
// not private. It returns the empty string for anything else.
func (g *Graph) safePath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" || strings.HasPrefix(path, "/") || strings.HasPrefix(path, "\\") || strings.HasPrefix(path, "~") ||
		(len(path) >= 2 && path[1] == ':') || strings.Contains(path, "..") {
		return ""
	}
	if fi, ok := g.pathFile[path]; ok {
		f := g.scan.GetFiles()[fi]
		if f.GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE || f.GetSkipped() == "private" {
			return ""
		}
	}
	return path
}

// pageRecentWork adds the recent changes to the data of a page, grouped as the board groups them:
// under the task of the summary that explains each one, and the rest as the other changes. A task
// is written only when a change that the page holds names it, so a task that changed only
// private files stays out. Each card carries the task of its change note.
func (g *Graph) pageRecentWork(data *pageData, number []int, numberOfID func(string) int) {
	// The tasks keep the order of the summary. A task gets its number by its first change that the page holds.
	shown := map[string]bool{}
	for _, c := range g.summary.GetRecentChanges() {
		if g.safePath(c.GetPath()) != "" {
			shown[c.GetTaskId()] = true
		}
	}
	work := map[string]int{}
	for _, w := range g.summary.GetRecentWork() {
		if !shown[w.GetTaskId()] {
			continue
		}
		clean := exportWork(Work{TaskID: w.GetTaskId(), Label: w.GetLabel(), Title: w.GetTitle(), Asked: w.GetAsked(), Done: w.GetDone()})
		data.Work = append(data.Work, pageWork{ID: clean.TaskID, Label: clean.Label, Title: clean.Title, Asked: clean.Asked, Done: clean.Done})
		work[w.GetTaskId()] = len(data.Work)
	}
	for _, c := range g.summary.GetRecentChanges() {
		if p := g.safePath(c.GetPath()); p != "" {
			data.Changes = append(data.Changes, pageChange{Item: numberOfID(c.GetItemId()), Path: p, Change: c.GetChange(), Work: work[c.GetTaskId()]})
		}
	}
	// A card carries its own change note, and only when its task is on the page.
	for at, n := range number {
		if n < 0 || (g.nnote[at] < 0 && g.nchanged[at] == 0) {
			continue
		}
		c := g.card(int32(at))
		if w := work[c.GetChangeTaskId()]; w > 0 {
			data.Items[n].Work, data.Items[n].Note = w, exportSentence(c.GetChangeNote())
		}
	}
	data.Contents.Recent = len(data.Changes) > 0
}

// exportPage writes the graph as one page that opens offline.
func (g *Graph) exportPage(contents *lgtmv1.ArchitectureExportContents) ([]byte, error) {
	rev := g.revision
	if len(rev) > 12 {
		rev = rev[:12]
	}
	data := pageData{
		Version: pageVersion, Title: g.n[0].label, Summary: g.n[0].summary, Revision: firstOf(rev, "unknown"),
		Items: []pageItem{}, Links: [][6]any{}, Tour: []pageStop{}, Flows: []pageFlow{}, Screens: []pageScreen{},
		Changes: []pageChange{}, Work: []pageWork{}, Findings: []pageFinding{},
	}
	if t := g.info.GetCreatedAt(); t != nil {
		data.Created = t.AsTime().UTC().Format("2006-01-02")
	}

	// Items in the order of the tree. A definition follows its file, and an item whose parent was
	// left out is left out too.
	number := make([]int, len(g.n))
	for i := range number {
		number[i] = -1
	}
	for _, at := range g.byPre {
		n := &g.n[at]
		if (n.kind == kindFile || n.kind == kindSymbol) && g.safePath(n.path) == "" {
			continue
		}
		number[at] = len(data.Items)
		item := pageItem{
			ID: n.id, Kind: kindWord(n.kind), Parent: -1, Label: n.label, Summary: n.summary, Technical: g.technical[at],
			Path: g.safePath(n.path), Process: g.processLabel(at), Files: g.nfiles[at],
		}
		switch n.kind {
		case kindSymbol, kindStore, kindExternal:
			item.Detail = g.card(at).GetDetailKind()
		}
		if item.Path != "" {
			item.Line = n.line
		}
		if n.status != statusNone && n.status != statusShipped {
			item.Status = statusWords[n.status]
		}
		if p := g.parent[at]; p >= 0 {
			item.Parent = number[p]
			if item.Parent < 0 {
				// The parent was left out, so the item is left out too.
				number[at] = -1
				continue
			}
		}
		if n.kind == kindEndpoint {
			ep := g.scan.GetEndpoints()[n.ref]
			item.Method, item.Address = ep.GetMethod(), ep.GetAddress()
		}
		if contents.GetNotes() {
			item.Notes = g.notes[at]
		}
		data.Items = append(data.Items, item)
	}
	numberOf := func(at int32) int {
		for at >= 0 && number[at] < 0 {
			at = g.parent[at]
		}
		if at < 0 {
			return 0
		}
		return number[at]
	}
	numberOfID := func(id string) int {
		if at, ok := g.byID[id]; ok {
			return numberOf(at)
		}
		return -1
	}

	// The single connections, gathered between the items of the page by kind and basis. A
	// connection of a definition stays at the definition, so the board of a file draws it.
	type linkKey struct {
		from, to int
		kind     uint8
		inferred bool
	}
	gathered := map[linkKey]int{}
	for i := range g.edges {
		e := &g.edges[i]
		from, to := numberOf(e.from), numberOf(e.to)
		if from == to {
			continue
		}
		key := linkKey{from, to, e.kind, e.flags&edgeInferred != 0}
		at, ok := gathered[key]
		if !ok {
			inferred := 0
			if key.inferred {
				inferred = 1
			}
			at = len(data.Links)
			gathered[key] = at
			data.Links = append(data.Links, [6]any{from, to, linkWord(lgtmv1.ArchitectureLinkKind(e.kind)), uint32(0), 0, inferred})
		}
		link := &data.Links[at]
		link[3] = link[3].(uint32) + 1
		if e.flags&edgeCross != 0 {
			link[4] = 1
		}
	}

	evidence := func(list []*lgtmv1.ArchitectureEvidence) []string {
		var out []string
		for _, ev := range list {
			if p := g.safePath(ev.GetPath()); p != "" {
				out = append(out, place(p, ev.GetLine()))
			}
		}
		return out
	}
	steps := func(list []*lgtmv1.ArchitectureFlowStep) []pageStep {
		out := make([]pageStep, 0, len(list))
		for _, s := range list {
			step := pageStep{Item: numberOfID(s.GetItemId()), Label: s.GetLabel(), Note: s.GetNote(), Process: s.GetProcess(),
				Crosses: s.GetCrossesProcess(), Evidence: evidence(s.GetEvidence())}
			if s.GetLinkKind() != 0 {
				step.Kind = linkWord(s.GetLinkKind())
			}
			out = append(out, step)
		}
		return out
	}

	sum := g.summary
	for _, stop := range sum.GetTour() {
		data.Tour = append(data.Tour, pageStop{Item: numberOfID(stop.GetItemId()), Title: stop.GetTitle(), Note: stop.GetNote()})
	}
	if contents.GetFlows() {
		for _, f := range sum.GetFlows() {
			data.Flows = append(data.Flows, pageFlow{Title: f.GetTitle(), Description: f.GetDescription(), Steps: steps(f.GetSteps())})
		}
		data.Contents.Flows = len(data.Flows) > 0
	}
	for _, s := range sum.GetScreens() {
		at := numberOfID(s.GetItemId())
		if at < 0 {
			continue
		}
		screen := pageScreen{Item: at, Label: s.GetLabel(), Route: s.GetRoute(), Path: g.safePath(s.GetPath())}
		if contents.GetFlows() && s.GetWalkthrough() != nil {
			screen.Walk = steps(s.GetWalkthrough().GetSteps())
			data.Contents.Flows = true
		}
		data.Screens = append(data.Screens, screen)
	}
	if contents.GetNotes() {
		for _, item := range data.Items {
			if len(item.Notes) > 0 {
				data.Contents.Notes = true
				break
			}
		}
	}
	if contents.GetRecentWork() {
		g.pageRecentWork(&data, number, numberOfID)
	}
	if contents.GetHealth() {
		for _, f := range g.openFindings() {
			finding := pageFinding{Severity: f.GetSeverity(), Title: f.GetTitle(), Detail: f.GetDetail(), Evidence: evidence(f.GetEvidence())}
			for _, id := range f.GetItemIds() {
				if at := numberOfID(id); at >= 0 {
					finding.Items = append(finding.Items, at)
				}
			}
			data.Findings = append(data.Findings, finding)
		}
		data.Contents.Health = len(data.Findings) > 0
	}

	raw, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	err = pageTemplate.Execute(&out, struct {
		Title, Policy string
		Style         template.CSS
		Script        template.JS
		Data          template.JS
	}{
		Title: "Architecture of " + data.Title, Policy: pagePolicy(pageScript, pageStyle),
		Style: template.CSS(pageStyle), Script: template.JS(pageScript), Data: template.JS(raw),
	})
	return out.Bytes(), err
}
