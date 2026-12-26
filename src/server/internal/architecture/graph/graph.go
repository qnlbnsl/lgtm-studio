package graph

import (
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/webaddress"
)

// Short names of the kinds of an item.
const (
	kindSystem   = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_SYSTEM
	kindArea     = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_AREA
	kindFolder   = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_FOLDER
	kindFile     = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_FILE
	kindSymbol   = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_SYMBOL
	kindEndpoint = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_ENDPOINT
	kindStore    = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_STORE
	kindExternal = lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_EXTERNAL
)

// Short names of the statuses of an item.
const (
	statusNone          = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_UNSPECIFIED
	statusShipped       = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_SHIPPED
	statusTest          = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_TEST
	statusGenerated     = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_GENERATED
	statusVendored      = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_VENDORED
	statusLegacy        = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_LEGACY
	statusExperiment    = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_EXPERIMENT
	statusDocumentation = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_DOCUMENTATION
	statusTooling       = lgtmv1.ArchitectureStatus_ARCHITECTURE_STATUS_TOOLING
)

// The flags of a node.
const (
	// flagEntry marks a place where a process starts or work enters.
	flagEntry = 1 << iota
	// flagCorrected marks a card that a correction of the person changed.
	flagCorrected
	// flagSatellite marks a store, an external or an endpoint without a file. It hangs below the
	// system and is never a card inside the system board.
	flagSatellite
	// flagExported marks a definition that other files can name.
	flagExported
	// flagService marks a package that the dedicated agent marked as an outside service with
	// architecture_describe. Its label is the plain name of the service.
	flagService
)

// Who wrote the label and the summary of a node.
const (
	byScan = iota
	byAgent
	byPerson
)

// The kinds of entry that a node or something inside it holds, as bits.
const (
	entScreen = 1 << iota
	entServer
	entProgram
	entOther
	entEndpoint
)

// node is one item of a graph. The tree fields of the items are kept in arrays of the Graph, so
// that the loops over connections touch little memory.
type node struct {
	id      string
	label   string
	summary string
	path    string
	kind    lgtmv1.ArchitectureItemKind
	status  lgtmv1.ArchitectureStatus
	line    uint32
	endLine uint32
	// ref is the index of the thing in its list of the scan: the file, the definition inside its
	// file, the endpoint, the store or the external. For an area it is the index in Graph.areas.
	ref int32
	// file is the index of the scan file of a file, a definition or an endpoint, or -1.
	file  int32
	flags uint8
	by    uint8
}

// Graph is one built graph. It is safe for concurrent readers and is never changed after Build.
type Graph struct {
	id, repositoryID, jobID string
	scan                    *linkv1.ArchitectureScan
	plan                    *lgtmv1.ArchitecturePlan
	derived                 bool
	// blueprint marks a graph planned before its code exists. Every card of it is planned.
	blueprint bool
	// extClass is the class of every external of the scan, for the choice of outside cards.
	extClass []uint8
	areas    []area
	areaByID map[string]int32
	revision string

	// The items. Item 0 is the system.
	n      []node
	parent []int32
	kids   [][]int32
	// sats are the satellites of the system.
	sats []int32
	// pre and end number the items in the order of the tree, so that item a holds item b exactly
	// when pre[a] <= pre[b] < end[a]. byPre is the item of each number.
	pre, end []int32
	byPre    []int32
	depth    []int16
	// level is the item that stands for an item among files: the file of a definition or of an
	// endpoint, and the item itself otherwise.
	level []int32
	// proc is the index of the process of an item, or -1 when it is shared or unknown.
	proc     []int16
	ent      []uint8
	nfiles   []uint32
	nlines   []uint32
	nchanged []uint32
	// nnote is, for each item, the index in work of the newest task that changed a file inside it,
	// or -1.
	nnote []int32
	work  []Work
	// noteCards are the changed cards that the agent chooses from (notes.go), noteAt the index of
	// each by its item, cardNote the accepted note of each card that has one, and noteTests the
	// changed tests, which carry no note.
	noteCards []noteCard
	noteAt    map[int32]int
	cardNote  map[int32]string
	noteTests map[int32]bool
	// dirNames and baseNames are the folders and the file names of the scan in lower case, gathered
	// once for the check of notes.
	namesOnce           sync.Once
	dirNames, baseNames map[string]bool
	nfindings           []uint32
	degree              []uint32
	byID                map[string]int32

	pathFile  map[string]int32
	fileNode  []int32
	symStart  []int32
	epNode    []int32
	storeNode []int32
	extNode   []int32
	areaOf    []int32
	procs     []*lgtmv1.ArchitectureProcess
	procByID  map[string]int16

	// The connections. edges are sorted by the tree number of their start, and ein lists them by
	// the tree number of their end. fedges gather them between the levels of their ends.
	edges  []edge
	ein    []int32
	fedges []fedge
	fin    []int32
	fstart []int32
	fcount []int32
	stated []stated

	details map[int32]string
	// technical holds the sentence in developer terms of an item that has one.
	technical map[int32]string
	// required holds the items that need a description (importance.go). described is the state of
	// the description of every required item, filler says why a description is not used, and worded
	// are the descriptions that the map holds (descriptions.go).
	required  map[int32]bool
	described map[int32]uint8
	filler    map[int32]string
	worded    []wordedItem
	// refused are the descriptions that this build found to be filler for the first time.
	refused []Description
	// fromPlan are the plan's descriptions that passed the check and that no saved description replaced.
	fromPlan []Description
	// planRefused gives the plan's descriptions that did not count the reason, by their index.
	planRefused map[int]string
	notes       map[int32][]string
	corrections []*lgtmv1.ArchitectureCorrection
	corrNodes   [][2]int32
	findings    []*lgtmv1.ArchitectureFinding
	findNodes   [][]int32
	checks      []*lgtmv1.ArchitectureHealthCheck
	flows       []*lgtmv1.ArchitectureFlow
	flowNodes   [][]int32
	info        *lgtmv1.ArchitectureGraphInfo
	summary     *lgtmv1.ArchitectureGraph
	// invalidReferences are the references of the plan that name nothing in the scan.
	invalidReferences []invalidReference
}

// builder holds what only the build needs.
type builder struct {
	g    *Graph
	in   Input
	scan *linkv1.ArchitectureScan
	// symNames holds, for a scan file, the index of each of its definitions by name.
	symNames map[int32]map[string]int32
	// invalid are the references of the plan that name nothing, by their group.
	invalid []invalidReference
	// applied says which corrections were applied. It is parallel to Graph.corrections.
	applied []bool
	// override gives a file the area that a correction moved it to.
	override map[int32]int32
	// unresolvedImports, unansweredCalls and lostReferences are what the scan could not connect.
	unresolvedImports []evidenceAt
	unansweredCalls   []int32
	// importsRead counts the imports of the repository's own files that the scan tried to resolve.
	importsRead int
	// planned gives an item the index of the plan's description of it.
	planned map[int32]int
	// sentences gives each sentence that descriptions carry, in lower case, the items that carry it.
	sentences      map[string]map[string]bool
	lostReferences int
	ignoredFiles   []string
	// unmapped is the index, in Graph.areas, of the area of the files that no area claims.
	unmapped int32
	changes  []*lgtmv1.ArchitectureChange
	// work are the tasks that explain recent changes, workRank orders Input.Work by its newest
	// listed commit, and workCommits holds the listed commits of each task, newest first.
	work        []*lgtmv1.ArchitectureWork
	workRank    []int
	workCommits [][]string
	// commitOwner is, for each commit of the scan's list, the index in Input.Work of the task that
	// recorded it, or -1.
	commitOwner []int32
	changedNode map[int32]bool
}

// invalidReference is one reference of the plan that names nothing in the scan.
type invalidReference struct {
	field, value string
}

// evidenceAt is one place in the source.
type evidenceAt struct {
	file int32
	line uint32
	note string
}

// sourceContracts keeps the plan, the endpoint index and the coverage counts on the
// same evidence. A declaration in documentation cannot claim an identifier before
// the source declaration. A real handler still stands on its own.
func sourceContracts(scan *linkv1.ArchitectureScan) *linkv1.ArchitectureScan {
	const documentation = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION
	docs := map[string]bool{}
	sources := map[string]bool{}
	changed := false
	for _, file := range scan.GetFiles() {
		if slices.Contains(file.GetHints(), importpaths.ContractSource) {
			sources[file.GetPath()] = true
		} else if file.GetCategory() == documentation {
			docs[file.GetPath()] = true
		} else if file.GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE && importpaths.DocumentationSource(file.GetPath()) {
			docs[file.GetPath()] = true
			changed = true
		}
	}
	for _, ep := range scan.GetEndpoints() {
		if path := ep.GetDeclaredPath(); path != "" && !sources[path] && (docs[path] || importpaths.DocumentationSource(path)) {
			docs[path] = true
			changed = true
		}
	}
	if !changed {
		return scan
	}

	// The input can be shared with another build. Only copy a scan that disagrees
	// with its files about which declarations belong to the product.
	out := proto.Clone(scan).(*linkv1.ArchitectureScan)
	for _, file := range out.Files {
		if docs[file.GetPath()] {
			file.Category = documentation
		}
	}
	removed := map[string]bool{}
	kept := out.Endpoints[:0]
	for _, ep := range out.Endpoints {
		if docs[ep.GetDeclaredPath()] {
			if ep.GetPath() == "" {
				removed[ep.GetId()] = true
				continue
			}
			ep.DeclaredPath, ep.DeclaredLine = "", 0
		}
		kept = append(kept, ep)
	}
	out.Endpoints = kept
	for _, ep := range kept {
		delete(removed, ep.GetId())
	}
	for _, call := range out.RemoteCalls {
		if removed[call.GetEndpointId()] {
			call.EndpointId, call.Match = "", webaddress.None
		}
	}
	return out
}

// Build makes the graph of one scan.
func Build(in Input) (*Graph, error) {
	if in.Scan == nil {
		return nil, errors.New("A graph needs a scan.")
	}
	in.Scan = sourceContracts(in.Scan)
	g := &Graph{
		id: in.ID, repositoryID: in.RepositoryID, jobID: in.JobID,
		scan: in.Scan, plan: in.Plan, revision: in.Scan.GetRevision(), blueprint: in.Blueprint,
		details: map[int32]string{}, technical: map[int32]string{}, notes: map[int32][]string{},
	}
	// A plan that no agent submitted was derived from the folders, by this build or by an
	// earlier one that was saved.
	g.derived = !in.AgentReviewed
	if g.plan == nil {
		g.plan = DefaultPlan(in.Scan)
		g.derived = true
	}
	b := &builder{g: g, in: in, scan: in.Scan, symNames: map[int32]map[string]int32{}, override: map[int32]int32{}, changedNode: map[int32]bool{}}
	b.readPlan()
	b.indexScan()
	b.readCorrections()
	b.moveBeforeLayout()
	b.layout()
	if b.moveFolders() {
		b.layout()
	}
	b.describe()
	b.correctItems()
	b.connect()
	b.correctLinks()
	b.order()
	b.sortEdges()
	b.findChanges()
	b.findFindings()
	b.readFlows()
	b.finish()
	return g, nil
}

// readPlan reads the areas of the plan and keeps its faults as invalid references.
func (b *builder) readPlan() {
	g := b.g
	var problems []Problem
	g.areas, g.areaByID, problems = readAreas(g.plan)
	for _, p := range problems {
		b.invalid = append(b.invalid, invalidReference{field: p.Field, value: p.Message})
	}
}

// indexScan indexes the files and the processes of the scan and gives each file its area.
func (b *builder) indexScan() {
	g := b.g
	files := b.scan.GetFiles()
	g.pathFile = make(map[string]int32, len(files))
	for i, f := range files {
		if _, dup := g.pathFile[f.GetPath()]; !dup {
			g.pathFile[f.GetPath()] = int32(i)
		}
	}
	g.procByID = map[string]int16{}
	for _, p := range b.scan.GetProcesses() {
		if _, dup := g.procByID[p.GetId()]; dup || p.GetId() == "" {
			continue
		}
		label := p.GetName()
		if label == "" {
			label = p.GetId()
		}
		g.procByID[p.GetId()] = int16(len(g.procs))
		g.procs = append(g.procs, &lgtmv1.ArchitectureProcess{Id: p.GetId(), Label: label, Kind: p.GetKind(), EntryPath: p.GetEntryPath()})
	}
	b.unmapped = int32(len(g.areas))
	g.areaOf = assignFiles(b.scan, g.areas, compilePatterns(g.plan.GetIgnore()))
	for i, a := range g.areaOf {
		if a == ignored {
			b.ignoredFiles = append(b.ignoredFiles, files[i].GetPath())
		}
		// A second file of the same path is never drawn.
		if a >= 0 && g.pathFile[files[i].GetPath()] != int32(i) {
			g.areaOf[i] = notDrawn
		}
	}
}

// process returns the index of a process by its identifier. A process that the scan names on a
// file and does not list is added, so that its files still count as one process.
func (b *builder) process(id string) int16 {
	if id == "" {
		return -1
	}
	g := b.g
	if p, ok := g.procByID[id]; ok {
		return p
	}
	g.procByID[id] = int16(len(g.procs))
	g.procs = append(g.procs, &lgtmv1.ArchitectureProcess{Id: id, Label: id})
	return g.procByID[id]
}

// add appends an item below its parent.
func (b *builder) add(n node, parent int32, attach bool) int32 {
	g := b.g
	i := int32(len(g.n))
	g.n = append(g.n, n)
	g.parent = append(g.parent, parent)
	g.kids = append(g.kids, nil)
	depth := int16(0)
	if parent >= 0 {
		depth = g.depth[parent] + 1
		if attach {
			g.kids[parent] = append(g.kids[parent], i)
		}
	}
	g.depth = append(g.depth, depth)
	g.byID[n.id] = i
	return i
}

// uniqueID returns the identifier, or the identifier with a counter when an item already has it.
func (b *builder) uniqueID(id string) string {
	if _, taken := b.g.byID[id]; !taken {
		return id
	}
	for k := 2; ; k++ {
		next := id + "~" + itoa(k)
		if _, taken := b.g.byID[next]; !taken {
			return next
		}
	}
}

// layout makes the items: the system, the areas, the folders of large areas, the files, their
// definitions, the endpoints, the stores and the externals.
func (b *builder) layout() {
	g := b.g
	files := b.scan.GetFiles()
	size := len(files) + len(g.areas) + 64
	for _, f := range files {
		size += len(f.GetSymbols())
	}
	g.n = make([]node, 0, size)
	g.parent = make([]int32, 0, size)
	g.kids = make([][]int32, 0, size)
	g.depth = make([]int16, 0, size)
	g.sats = nil
	g.byID = make(map[string]int32, size)
	b.add(node{id: "sys", kind: kindSystem, ref: -1, file: -1, status: statusShipped}, -1, false)

	// The files of each area, after the corrections that moved some. The last list holds the
	// files that no area claims.
	um := int(b.unmapped)
	own := make([][]int32, um+1)
	for fi, a := range g.areaOf {
		if a < 0 {
			continue
		}
		if to, moved := b.override[int32(fi)]; moved {
			a = to
		}
		own[a] = append(own[a], int32(fi))
	}
	// The area of unclaimed files exists only while a file needs it.
	g.areas = g.areas[:um]
	if len(own[um]) > 0 {
		g.areas = append(g.areas, area{
			id: unmappedID, parent: -1, depth: 1, index: -1, node: -1, label: "Not mapped",
			summary: "Files that no area of the plan claims.",
		})
	}
	for depth := 1; depth <= maxAreaDepth; depth++ {
		for i := range g.areas {
			a := &g.areas[i]
			if a.depth != depth {
				continue
			}
			parent := int32(0)
			if a.parent >= 0 {
				parent = g.areas[a.parent].node
			}
			by := uint8(byScan)
			if b.in.AgentReviewed && !g.derived && a.index >= 0 {
				by = byAgent
			}
			a.node = b.add(node{id: "a:" + a.id, kind: kindArea, label: a.label, summary: a.summary, ref: int32(i), file: -1, by: by}, parent, true)
			if a.details != "" {
				g.details[a.node] = a.details
			}
			if a.technical != "" {
				g.technical[a.node] = a.technical
			}
		}
	}
	g.fileNode = make([]int32, len(files))
	for i := range g.fileNode {
		g.fileNode[i] = -1
	}
	for i := range g.areas {
		list := own[i]
		if len(list) == 0 {
			continue
		}
		sort.Slice(list, func(x, y int) bool { return files[list[x]].GetPath() < files[list[y]].GetPath() })
		b.group(g.areas[i].node, int32(i), list)
	}
	g.symStart = make([]int32, len(files))
	for fi := range files {
		g.symStart[fi] = -1
		fn := g.fileNode[fi]
		if fn < 0 {
			continue
		}
		f := files[fi]
		g.symStart[fi] = int32(len(g.n))
		for si, s := range f.GetSymbols() {
			name := s.GetName()
			if s.GetReceiver() != "" {
				name = s.GetReceiver() + "." + name
			}
			if name == "" {
				name = "line " + itoa(int(s.GetLine()))
			}
			flags := uint8(0)
			if s.GetExported() {
				flags = flagExported
			}
			end := s.GetEndLine()
			if end < s.GetLine() {
				end = s.GetLine()
			}
			b.add(node{
				id: b.uniqueID("s:" + f.GetPath() + "#" + name), kind: kindSymbol, label: name, summary: s.GetDoc(),
				path: f.GetPath(), line: s.GetLine(), endLine: end, ref: int32(si), file: int32(fi), flags: flags,
			}, fn, true)
		}
	}
	g.epNode = make([]int32, len(b.scan.GetEndpoints()))
	for i, ep := range b.scan.GetEndpoints() {
		g.epNode[i] = -1
		id := "e:" + ep.GetId()
		if _, dup := g.byID[id]; dup || ep.GetId() == "" {
			continue
		}
		n := node{id: id, kind: kindEndpoint, label: endpointLabel(ep), summary: ep.GetDoc(), ref: int32(i), file: -1, flags: flagEntry}
		parent, attach := int32(0), false
		if fi, ok := g.pathFile[ep.GetPath()]; ok && ep.GetPath() != "" && g.fileNode[fi] >= 0 {
			parent, attach = g.fileNode[fi], true
			n.path, n.line, n.file = ep.GetPath(), ep.GetLine(), fi
		} else if fi, ok := g.pathFile[ep.GetDeclaredPath()]; ok && ep.GetDeclaredPath() != "" && g.fileNode[fi] >= 0 {
			parent, attach = g.fileNode[fi], true
			n.path, n.line, n.file = ep.GetDeclaredPath(), ep.GetDeclaredLine(), fi
		} else {
			n.flags |= flagSatellite
			n.status = statusShipped
			n.path, n.line = ep.GetPath(), ep.GetLine()
			if n.path == "" {
				n.path, n.line = ep.GetDeclaredPath(), ep.GetDeclaredLine()
			}
		}
		g.epNode[i] = b.add(n, parent, attach)
		if !attach {
			g.sats = append(g.sats, g.epNode[i])
		}
	}
	g.storeNode = make([]int32, len(b.scan.GetStores()))
	for i, st := range b.scan.GetStores() {
		g.storeNode[i] = -1
		id := "t:" + st.GetId()
		if _, dup := g.byID[id]; dup || st.GetId() == "" {
			continue
		}
		label := st.GetName()
		if label == "" {
			label = st.GetId()
		}
		g.storeNode[i] = b.add(node{
			id: id, kind: kindStore, label: label, path: st.GetDefinedPath(), line: st.GetDefinedLine(),
			ref: int32(i), file: -1, flags: flagSatellite, status: statusShipped,
		}, 0, false)
		g.sats = append(g.sats, g.storeNode[i])
	}
	g.extNode = make([]int32, len(b.scan.GetExternals()))
	for i, x := range b.scan.GetExternals() {
		g.extNode[i] = -1
		id := "x:" + x.GetId()
		if _, dup := g.byID[id]; dup || x.GetId() == "" {
			continue
		}
		label := x.GetName()
		if label == "" {
			label = x.GetId()
		}
		status := statusShipped
		if x.GetDevelopmentOnly() {
			status = statusTooling
		}
		g.extNode[i] = b.add(node{id: id, kind: kindExternal, label: label, ref: int32(i), file: -1, flags: flagSatellite, status: status}, 0, false)
		g.sats = append(g.sats, g.extNode[i])
	}
}

// commonDir returns the deepest folder that holds every file of a list sorted by path.
func (b *builder) commonDir(list []int32) string {
	files := b.scan.GetFiles()
	first, last := dirOf(files[list[0]].GetPath()), dirOf(files[list[len(list)-1]].GetPath())
	for first != "" && !under(last, first) {
		first = dirOf(first)
	}
	return first
}

// group hangs the files of an area below it. A small list hangs directly. A large list is split
// by folder, again and again, until no board is huge.
func (b *builder) group(parent, areaIndex int32, list []int32) {
	if len(list) <= FolderThreshold {
		for _, fi := range list {
			b.addFile(parent, fi, "")
		}
		return
	}
	b.split(parent, areaIndex, b.commonDir(list), list)
}

// split hangs the files of one folder below an item: the files directly inside as files, and each
// folder inside as a folder item.
func (b *builder) split(parent, areaIndex int32, base string, list []int32) {
	files := b.scan.GetFiles()
	skip := 0
	if base != "" {
		skip = len(base) + 1
	}
	for i := 0; i < len(list); {
		rest := files[list[i]].GetPath()[skip:]
		cut := strings.IndexByte(rest, '/')
		if cut < 0 {
			b.addFile(parent, list[i], base)
			i++
			continue
		}
		head := rest[:cut+1]
		k := i + 1
		for k < len(list) && strings.HasPrefix(files[list[k]].GetPath()[skip:], head) {
			k++
		}
		part := list[i:k]
		i = k
		if len(part) == 1 {
			b.addFile(parent, part[0], base)
			continue
		}
		dir := b.commonDir(part)
		id := "d:" + dir
		if _, taken := b.g.byID[id]; taken {
			id = b.uniqueID(id + "@" + b.g.areas[areaIndex].id)
		}
		fnode := b.add(node{id: id, kind: kindFolder, label: dir[skip:], path: dir, ref: areaIndex, file: -1}, parent, true)
		if len(part) <= FolderThreshold {
			for _, fi := range part {
				b.addFile(fnode, fi, dir)
			}
			continue
		}
		b.split(fnode, areaIndex, dir, part)
	}
}

// addFile hangs one file below an item. Its name is its path below the base folder.
func (b *builder) addFile(parent, fi int32, base string) {
	f := b.scan.GetFiles()[fi]
	label := baseOf(f.GetPath())
	if base != "" && under(f.GetPath(), base) {
		label = f.GetPath()[len(base)+1:]
	}
	b.g.fileNode[fi] = b.add(node{
		id: "f:" + f.GetPath(), kind: kindFile, label: label, path: f.GetPath(), ref: fi, file: fi,
	}, parent, true)
}

// endpointLabel names an endpoint: its method and address for a web request, the service and the
// method for a remote call, and the address otherwise.
func endpointLabel(ep *linkv1.ArchitectureScanEndpoint) string {
	address := ep.GetAddress()
	if ep.GetKind() == linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC {
		parts := strings.Split(strings.Trim(address, "/"), "/")
		if len(parts) == 2 {
			service := parts[0]
			if i := strings.LastIndexByte(service, '.'); i >= 0 {
				service = service[i+1:]
			}
			return service + "." + parts[1]
		}
	}
	if ep.GetMethod() != "" {
		return ep.GetMethod() + " " + address
	}
	if address == "" {
		return ep.GetId()
	}
	return address
}

// itoa writes a small number.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// symbol returns the index, in a scan file, of the definition of a name, or -1. A name may be
// written with its receiver, such as `Server.Start`.
func (b *builder) symbol(fi int32, name string) int32 {
	if name == "" {
		return -1
	}
	names, ok := b.symNames[fi]
	if !ok {
		symbols := b.scan.GetFiles()[fi].GetSymbols()
		names = make(map[string]int32, len(symbols))
		for si, s := range symbols {
			if _, dup := names[s.GetName()]; !dup {
				names[s.GetName()] = int32(si)
			}
			if s.GetReceiver() != "" {
				full := s.GetReceiver() + "." + s.GetName()
				if _, dup := names[full]; !dup {
					names[full] = int32(si)
				}
			}
		}
		b.symNames[fi] = names
	}
	if si, ok := names[name]; ok {
		return si
	}
	return -1
}

// inside reports whether item a holds item b, or is item b.
func (g *Graph) inside(a, b int32) bool {
	return g.pre[a] <= g.pre[b] && g.pre[b] < g.end[a]
}

// holds reports the same as inside, by walking the parents. The build uses it before the items
// are numbered.
func (g *Graph) holds(a, b int32) bool {
	for x := b; x >= 0; x = g.parent[x] {
		if x == a {
			return true
		}
	}
	return false
}

// areaNodeOf returns the nearest area that holds an item, or the system.
func (g *Graph) areaNodeOf(i int32) int32 {
	for x := i; x > 0; x = g.parent[x] {
		if g.n[x].kind == kindArea {
			return x
		}
	}
	return 0
}

// topOf returns the child of the system that holds an item.
func (g *Graph) topOf(i int32) int32 {
	x := i
	for x > 0 && g.parent[x] != 0 {
		x = g.parent[x]
	}
	return x
}
