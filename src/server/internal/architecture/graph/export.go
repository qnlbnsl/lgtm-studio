package graph

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The export holds paths, names, lines and the first sentences of comments. It never holds the
// content of a file or the value of a setting, because the graph never had them.

// The JSON export is compact, because a repository of several thousand files has tens of
// thousands of definitions and connections. Version 2 of its shape works like this:
//
//   - Each item is one line of "items". Its position in that list is its number.
//   - A link names its two items by their numbers, and it gives the line of the first connection
//     in the file where the link starts. Every connection of one kind between two items is one link.
//   - The definitions of a file are arrays inside the file: name, kind, first line, last line, and
//     1 when other files can name the definition.
//
// The header of the document says the same in a sentence, for a person who opens the file.

// exportItem is one item of the graph. The definitions of a file are written inside it.
type exportItem struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Parent      string   `json:"parent,omitempty"`
	Label       string   `json:"label"`
	Summary     string   `json:"summary,omitempty"`
	Technical   string   `json:"technical,omitempty"`
	Details     string   `json:"details,omitempty"`
	Path        string   `json:"path,omitempty"`
	Line        uint32   `json:"line,omitempty"`
	Status      string   `json:"status,omitempty"`
	AreaKind    string   `json:"area_kind,omitempty"`
	Process     string   `json:"process,omitempty"`
	Language    string   `json:"language,omitempty"`
	DetailKind  string   `json:"detail_kind,omitempty"`
	Method      string   `json:"method,omitempty"`
	Address     string   `json:"address,omitempty"`
	Files       uint32   `json:"files,omitempty"`
	Lines       uint32   `json:"lines,omitempty"`
	EntryPoint  bool     `json:"entry_point,omitempty"`
	Corrected   bool     `json:"corrected,omitempty"`
	DescribedBy string   `json:"described_by,omitempty"`
	Notes       []string `json:"notes,omitempty"`
	Symbols     [][]any  `json:"symbols,omitempty"`
	// ChangeNote is the item's own change note, and ChangeTaskID names the task that it belongs to.
	// Both are written only when the person chose the recent work, and an empty note stays out.
	ChangeNote   string `json:"change_note,omitempty"`
	ChangeTaskID string `json:"change_task_id,omitempty"`
}

// exportLink gathers the connections of one kind and one basis between two items.
type exportLink struct {
	From  int    `json:"from"`
	To    int    `json:"to"`
	Kind  string `json:"kind"`
	Basis string `json:"basis,omitempty"`
	// Connections is the number of single connections, when there are more than one.
	Connections uint32 `json:"n,omitempty"`
	// Line is the line of the first connection in the file where the link starts.
	Line           uint32 `json:"line,omitempty"`
	CrossesProcess bool   `json:"crosses_process,omitempty"`
	Label          string `json:"label,omitempty"`
	StatedBy       string `json:"stated_by,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

// exportShape is the sentence at the top of the JSON export.
const exportShape = "Each item is one line of items, and its position in that list is its number. " +
	"A link names its two items by their numbers. Its basis is observed unless it says otherwise. " +
	"Its n counts the single connections when there are more than one, and its line is the first of them in the file where it starts. " +
	"The definitions of a file are arrays of name, kind, first line, last line and 1 when other files can name them. " +
	"The export holds paths, names, lines and short descriptions, never the content of a file. " +
	"When it holds the recent work, recent_work names the tasks that explain the recent changes, each change names its task, and an item names the task of its change note."

// Export writes the graph as one file. A page reads every part of the contents, which name its
// optional parts. The JSON export reads only the recent work: without it, the file names no task.
func (g *Graph) Export(format lgtmv1.ArchitectureExportFormat, contents *lgtmv1.ArchitectureExportContents) (fileName, mediaType string, data []byte, err error) {
	rev := g.revision
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if rev == "" {
		rev = "unknown"
	}
	switch format {
	case lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON:
		data, err = g.exportJSON(contents.GetRecentWork())
		return "architecture-" + rev + ".json", "application/json", data, err
	case lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN:
		return "architecture-" + rev + ".md", "text/markdown; charset=utf-8", g.exportMarkdown(), nil
	case lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML:
		data, err = g.exportPage(contents)
		return "architecture-" + rev + ".html", "text/html; charset=utf-8", data, err
	}
	return "", "", nil, errors.New("The export format is not known.")
}

// protoJSON writes a message of the contract as JSON on one line, with the field names of the contract.
func protoJSON(m proto.Message) ([]byte, error) {
	raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// exportJSON writes the whole graph as one JSON document. Each item and each link is on its own
// line, so that a person can search the file and compare two exports. The tasks of the recent work
// go in only when recent is true, and their sentences pass exportSentence.
func (g *Graph) exportJSON(recent bool) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("{\n\"schema_version\": " + itoa(SchemaVersion))
	field := func(name string, value []byte) {
		out.WriteString(",\n\"" + name + "\": ")
		out.Write(value)
	}
	one := func(name string, m proto.Message) error {
		raw, err := protoJSON(m)
		if err != nil {
			return err
		}
		field(name, raw)
		return nil
	}
	list := func(name string, count int, at func(i int) ([]byte, error)) error {
		out.WriteString(",\n\"" + name + "\": [")
		for i := 0; i < count; i++ {
			raw, err := at(i)
			if err != nil {
				return err
			}
			if i > 0 {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
			out.Write(raw)
		}
		if count > 0 {
			out.WriteByte('\n')
		}
		out.WriteByte(']')
		return nil
	}
	shape, _ := json.Marshal(exportShape)
	field("shape", shape)
	if err := one("info", g.info); err != nil {
		return nil, err
	}

	// Items in the order of the tree. A definition is written inside its file.
	var items []int32
	number := make([]int32, len(g.n))
	for i := range number {
		number[i] = -1
	}
	for _, at := range g.byPre {
		if g.n[at].kind != kindSymbol {
			number[at] = int32(len(items))
			items = append(items, at)
		}
	}
	// numberOf gives the number of an item, or of the file of a definition.
	numberOf := func(at int32) int {
		for at >= 0 && number[at] < 0 {
			at = g.parent[at]
		}
		if at < 0 {
			return 0
		}
		return int(number[at])
	}
	if err := list("items", len(items), func(i int) ([]byte, error) {
		at := items[i]
		n := &g.n[at]
		c := g.card(at)
		item := exportItem{
			ID: n.id, Kind: kindWord(n.kind), Label: n.label, Summary: n.summary, Technical: g.technical[at], Details: g.details[at], Path: n.path, Line: n.line,
			Process: c.GetProcess(), Language: c.GetLanguage(), DetailKind: c.GetDetailKind(), Method: c.GetMethod(), Address: c.GetAddress(),
			Files: c.GetFiles(), Lines: c.GetLines(), EntryPoint: c.GetEntryPoint(), Corrected: c.GetCorrected(), Notes: g.notes[at],
		}
		if recent {
			item.ChangeNote, item.ChangeTaskID = exportSentence(c.GetChangeNote()), c.GetChangeTaskId()
		}
		if n.by > 0 {
			item.DescribedBy = [...]string{"scan", "agent", "person"}[n.by]
		}
		if n.status != statusNone {
			item.Status = statusWords[n.status]
		}
		if p := g.parent[at]; p >= 0 {
			item.Parent = g.n[p].id
		}
		if n.kind == kindArea {
			item.AreaKind = strings.ToLower(strings.TrimPrefix(g.areas[n.ref].kind.String(), "ARCHITECTURE_AREA_KIND_"))
		}
		if n.kind == kindFile {
			for _, k := range g.kids[at] {
				if s := &g.n[k]; s.kind == kindSymbol {
					exported := 0
					if s.flags&flagExported != 0 {
						exported = 1
					}
					item.Symbols = append(item.Symbols, []any{s.label, g.scan.GetFiles()[s.file].GetSymbols()[s.ref].GetKind(), s.line, s.endLine, exported})
				}
			}
		}
		return json.Marshal(item)
	}); err != nil {
		return nil, err
	}

	if err := list("links", len(g.fedges), func(i int) ([]byte, error) {
		fe := &g.fedges[i]
		link := exportLink{
			From: numberOf(fe.from), To: numberOf(fe.to), Kind: linkWord(lgtmv1.ArchitectureLinkKind(fe.kind)),
			CrossesProcess: fe.flags&edgeCross != 0,
		}
		if fe.count > 1 {
			link.Connections = fe.count
		}
		if basis := basisOf(fe.flags); basis != lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED {
			link.Basis = basisWord(basis)
		}
		first := &g.edges[fe.first]
		if fe.flags&edgeInferred != 0 {
			st := g.stated[first.aux]
			link.Label, link.Reason, link.StatedBy = st.label, st.reason, "agent"
			if st.person {
				link.StatedBy = "person"
			}
		} else {
			link.Line = first.line
		}
		return json.Marshal(link)
	}); err != nil {
		return nil, err
	}

	sum := g.summary
	// Without the recent work, a change names no task and no note, and a route that changed through
	// a task is left out, since only the task's commit says that it changed.
	changes := sum.GetRecentChanges()
	if !recent {
		changes = slices.DeleteFunc(slices.Clone(changes), func(c *lgtmv1.ArchitectureChange) bool { return c.GetRoute() != "" })
	}
	// As on the page, a task is named only through a change of a path that may be shown: a task
	// whose changes are all private files stays out, and a private change names no task and no note.
	shown := map[string]bool{}
	for _, c := range changes {
		if g.safePath(c.GetPath()) != "" {
			shown[c.GetTaskId()] = true
		}
	}
	var work []*lgtmv1.ArchitectureWork
	if recent {
		for _, w := range sum.GetRecentWork() {
			if !shown[w.GetTaskId()] {
				continue
			}
			clean := exportWork(Work{Title: w.GetTitle(), Asked: w.GetAsked(), Done: w.GetDone()})
			work = append(work, &lgtmv1.ArchitectureWork{TaskId: w.GetTaskId(), Label: w.GetLabel(), Title: clean.Title, Asked: clean.Asked, Done: clean.Done,
				Commits: w.GetCommits(), Changes: w.GetChanges()})
		}
	}
	lists := []struct {
		name  string
		count int
		at    func(i int) proto.Message
	}{
		{"processes", len(sum.GetProcesses()), func(i int) proto.Message { return sum.GetProcesses()[i] }},
		{"entry_points", len(sum.GetEntryPoints()), func(i int) proto.Message { return sum.GetEntryPoints()[i] }},
		{"screens", len(sum.GetScreens()), func(i int) proto.Message { return sum.GetScreens()[i] }},
		{"tour", len(sum.GetTour()), func(i int) proto.Message { return sum.GetTour()[i] }},
		{"flows", len(sum.GetFlows()), func(i int) proto.Message { return sum.GetFlows()[i] }},
		{"findings", len(sum.GetFindings()), func(i int) proto.Message { return sum.GetFindings()[i] }},
		{"recent_changes", len(changes), func(i int) proto.Message {
			c := changes[i]
			if !recent {
				return &lgtmv1.ArchitectureChange{ItemId: c.GetItemId(), Path: c.GetPath(), Change: c.GetChange(), AreaId: c.GetAreaId()}
			}
			c = proto.Clone(c).(*lgtmv1.ArchitectureChange)
			c.Note = exportSentence(c.GetNote())
			if g.safePath(c.GetPath()) == "" {
				c.TaskId, c.Note = "", ""
			}
			return c
		}},
		{"recent_work", len(work), func(i int) proto.Message { return work[i] }},
		{"corrections", len(sum.GetCorrections()), func(i int) proto.Message { return sum.GetCorrections()[i] }},
	}
	for _, l := range lists {
		if err := list(l.name, l.count, func(i int) ([]byte, error) { return protoJSON(l.at(i)) }); err != nil {
			return nil, err
		}
	}
	if err := one("coverage", g.info.GetCoverage()); err != nil {
		return nil, err
	}
	out.WriteString("\n}\n")
	return out.Bytes(), nil
}

// exportMarkdown writes the areas, the flows and the findings as one document that reads well on
// a plain terminal: short lines of text, lists and no tables.
func (g *Graph) exportMarkdown() []byte {
	var out strings.Builder
	line := func(parts ...string) {
		for _, s := range parts {
			out.WriteString(s)
		}
		out.WriteByte('\n')
	}
	info := g.info
	counts := info.GetCounts()
	cov := info.GetCoverage()
	line("# Architecture of ", g.n[0].label)
	line()
	if g.n[0].summary != "" {
		line(g.n[0].summary)
		line()
	}
	rev := g.revision
	if len(rev) > 12 {
		rev = rev[:12]
	}
	line("- Revision: ", firstOf(rev, "unknown"), ", branch ", firstOf(g.scan.GetBranch(), "(detached)"), ".")
	if g.scan.GetDirty() {
		line("- The checkout held ", plural(len(g.scan.GetDirtyPaths()), "uncommitted file"), " when it was scanned.")
	}
	if info.GetAgentReviewed() {
		line("- The dedicated agent chose the boundaries.")
	} else {
		line("- The boundaries follow the folders. No agent has reviewed them.")
	}
	line("- Size: ", plural(int(counts.GetFiles()), "file"), ", ", plural(int(counts.GetLines()), "line"), ", ",
		plural(int(counts.GetSymbols()), "definition"), ", ", plural(int(counts.GetEndpoints()), "endpoint"), ", ", plural(int(counts.GetStores()), "store"), ".")
	line("- Connections: ", itoa(int(counts.GetObservedConnections())), " observed in the source, ", itoa(int(counts.GetInferredConnections())),
		" stated by the agent or a person, ", itoa(int(counts.GetProcessConnections())), " between processes.")
	line("- A connection is observed when the scan found it in the source. It is inferred when the agent or a person stated it.")
	line()

	if len(g.procs) > 0 {
		line("## Processes")
		line()
		for _, p := range g.procs {
			text := "- " + p.GetLabel()
			if p.GetKind() != "" {
				text += " (" + p.GetKind() + ")"
			}
			if p.GetEntryPath() != "" {
				text += " starts in `" + p.GetEntryPath() + "`"
			}
			line(text, ".")
		}
		line()
	}

	line("## Areas")
	line()
	var walk func(at int32, depth int)
	walk = func(at int32, depth int) {
		n := &g.n[at]
		if n.kind != kindArea {
			return
		}
		text := strings.Repeat("  ", depth) + "- **" + n.label + "** (`" + n.id + "`, " + plural(int(g.nfiles[at]), "file")
		if n.status != statusShipped {
			text += ", " + statusWords[n.status]
		}
		if p := g.processLabel(at); p != "" {
			text += ", process " + p
		}
		text += ")"
		if n.summary != "" {
			text += ": " + n.summary
		}
		line(text)
		for _, k := range g.kids[at] {
			walk(k, depth+1)
		}
	}
	for _, k := range g.kids[0] {
		walk(k, 0)
	}
	line()

	// The arrows of the system view.
	got := g.gather(0, 0, 0)
	if len(got.list) > 0 {
		line("## Connections between the areas")
		line()
		for i := range got.list {
			bd := &got.list[i]
			text := "- " + g.n[bd.a].label + " uses " + g.n[bd.b].label + ": " + partsText(bd) + " (" + basisWord(bd.basis())
			if g.crosses(bd.a, bd.b, bd.crossing, bd.total) {
				text += ", crosses a process boundary"
			}
			line(text, ").")
		}
		line()
	}

	if len(g.flows) > 0 {
		line("## Flows")
		line()
		for _, f := range g.flows {
			line("### ", f.GetTitle())
			line()
			if f.GetDescription() != "" {
				line(f.GetDescription())
				line()
			}
			for i, s := range f.GetSteps() {
				text := itoa(i+1) + ". " + s.GetLabel() + " (`" + s.GetItemId() + "`"
				if s.GetProcess() != "" {
					text += ", process " + s.GetProcess()
				}
				text += ")"
				if i > 0 {
					text += " [" + basisWord(s.GetBasis())
					if s.GetLinkKind() != 0 {
						text += ", " + linkWord(s.GetLinkKind())
					}
					if s.GetCrossesProcess() {
						text += ", crosses a process boundary"
					}
					text += "]"
				}
				if s.GetNote() != "" {
					text += ": " + s.GetNote()
				}
				line(text)
				for _, ev := range s.GetEvidence() {
					line("   - `", place(ev.GetPath(), ev.GetLine()), "` ", ev.GetNote())
				}
			}
			line()
		}
	}

	if eps := g.summary.GetEntryPoints(); len(eps) > 0 {
		line("## Entry points")
		line()
		for i, e := range eps {
			if i >= 60 {
				line("- And ", itoa(len(eps)-60), " more.")
				break
			}
			line("- ", e.GetLabel(), " (", e.GetKind(), "): `", place(e.GetPath(), e.GetLine()), "`")
		}
		line()
	}
	if screens := g.summary.GetScreens(); len(screens) > 0 {
		line("## Screens")
		line()
		for i, s := range screens {
			if i >= 60 {
				line("- And ", itoa(len(screens)-60), " more.")
				break
			}
			text := "- " + s.GetLabel()
			if s.GetRoute() != "" {
				text += " at `" + s.GetRoute() + "`"
			}
			line(text, ": `", s.GetPath(), "`")
		}
		line()
	}
	var stores []int32
	for _, sn := range g.storeNode {
		if sn >= 0 {
			stores = append(stores, sn)
		}
	}
	if len(stores) > 0 {
		line("## Stores")
		line()
		for i, sn := range stores {
			if i >= 80 {
				line("- And ", itoa(len(stores)-80), " more.")
				break
			}
			line("- ", g.n[sn].label, " (", g.scan.GetStores()[g.n[sn].ref].GetKind(), "): ", g.n[sn].summary)
		}
		line()
	}

	if open := g.openFindings(); len(open) > 0 {
		line("## Findings")
		line()
		words := [...]string{"Note", "Note", "Warning", "Problem"}
		for _, f := range open {
			line("- ", words[min(int(f.GetSeverity()), 3)], ": ", f.GetTitle(), ". ", f.GetDetail())
			for i, ev := range f.GetEvidence() {
				if i >= 4 {
					break
				}
				line("  - `", place(ev.GetPath(), ev.GetLine()), "` ", ev.GetNote())
			}
		}
		line()
	}

	line("## Coverage")
	line()
	line("- Git tracks ", plural(int(cov.GetFilesTracked()), "file"), ". ", itoa(int(cov.GetFilesMapped())), " belong to an area, and ",
		itoa(int(cov.GetFilesUnassigned())), " belong to none.")
	for _, c := range cov.GetCategories() {
		text := "- " + c.GetCategory() + ": " + plural(int(c.GetFiles()), "file")
		if !c.GetMapped() {
			text += ", counted and not drawn"
		}
		line(text, ".")
	}
	if cov.GetPartial() {
		line("- The scan stopped at a limit, so the map is partial.")
	}
	for _, gap := range cov.GetGaps() {
		line("- Gap (", gap.GetKind(), "): ", gap.GetSentence())
	}
	line()

	if len(g.corrections) > 0 {
		line("## Corrections of a person")
		line()
		for _, c := range g.corrections {
			text := "- " + strings.ToLower(strings.TrimPrefix(c.GetKind().String(), "ARCHITECTURE_CORRECTION_KIND_")) + " `" + c.GetItemId() + "`"
			if c.GetToItemId() != "" {
				text += " to `" + c.GetToItemId() + "`"
			}
			if c.GetText() != "" {
				text += ": " + c.GetText()
			}
			if !c.GetApplied() {
				text += " (not applied, because the item no longer exists)"
			}
			line(text)
		}
		line()
	}
	return []byte(out.String())
}
