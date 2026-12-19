package graph

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The notes of changed cards. Each changed card gets its own distinct note, as the recent work of
// Floorplan 0.11.0 has. The rules below are the choices of the parity work of 2026-12-19.
//
// The dedicated agent writes the notes with architecture_describe, during the analysis or refresh
// that found the changes. It chooses the files and routes whose behaviour changed for the task,
// usually 3 to 15, and skips tests and drive-by edits. The graph lists the candidates with their
// evidence (the task's words, the task's commits that touched the card's file, and the other paths
// of those commits), and checks each note. A candidate is a file of product code that changed
// through a task, or a route whose handler a task's commit changed by its lines. An area that holds
// changed cards shows their count and carries a note only when the agent writes one for it. A card
// without an accepted note shows none; no other sentence takes its place. The graph only applies
// notes. The server stores them for one graph. The notes never count toward the coverage of the map.

const (
	// MaxChangeNotes is the most notes of one graph. A note beyond it is refused.
	MaxChangeNotes = 15
	// MinChangeNotes is how many notes the job asks for, or fewer when fewer cards changed.
	MinChangeNotes = 3
	// maxNoteCandidates is the most changed cards of one graph that the agent chooses from. The cards
	// of the newest tasks come first.
	maxNoteCandidates = 40
	// MaxNoteBytes bounds one note.
	MaxNoteBytes = 300
	// minNoteWords is the fewest words of a note.
	minNoteWords = 6
	// noteCommits is the most commits of the evidence of one card, and noteTouched the most
	// other paths of those commits.
	noteCommits = 5
	noteTouched = 10
)

// The refusals of a reference that names no card that may carry a note.
const (
	noteNoCard = "names no card that changed through a task in this graph. Use a path or an identifier from the list of changed cards."
	noteTest   = "is a test. Leave tests and drive-by edits out of the notes, and note the files and routes whose behaviour changed for the task."
)

// ChangeNote is one accepted note: the card it belongs to, the task through which the card
// changed, and the note.
type ChangeNote struct {
	Item, TaskID, Note string
}

// noteCard is one changed card that the agent may choose to note.
type noteCard struct {
	node       int32
	path, what string
	// task is the index in Graph.work of the task through which the card changed.
	task int32
	// commits are the indices in the scan's list of the task's commits that touched the path,
	// newest first.
	commits []int
}

// NoteTarget is a changed card that the agent may write a note for, with what the check of a note
// needs.
type NoteTarget struct {
	// Item is the identifier of the card, Path its file and TaskID the task through which it changed.
	Item, Path, TaskID string
	g                  *Graph
	at                 int32
	task               Work
}

// PendingNote is one changed card without a note, with the evidence that the agent reads.
type PendingNote struct {
	Item, Path, Label, Change string
	// Task names the task by its label and title, and Done says what the task's record says was done.
	Task, Done string
	// Commits are the task's commits that touched the card's file, shortened. Touched are the other
	// paths that those commits touched.
	Commits, Touched []string
}

// noteCategory reports whether a changed file of this category may carry a note: product code and
// the files around it, but no test and nothing that a tool wrote.
func noteCategory(c linkv1.ArchitectureFileCategory) bool {
	switch c {
	case linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST,
		linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_GENERATED,
		linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_LOCK,
		linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE:
		return false
	}
	return true
}

// chooseNoteCards keeps the changed cards that the agent chooses from and applies the saved notes.
func (b *builder) chooseNoteCards(cards []noteCard, rank func(int32) int) {
	g := b.g
	sort.SliceStable(cards, func(x, y int) bool { return rank(cards[x].task) < rank(cards[y].task) })
	if len(cards) > maxNoteCandidates {
		cards = cards[:maxNoteCandidates]
	}
	want := make(map[string][]int, len(cards))
	for i, c := range cards {
		want[c.path] = append(want[c.path], i)
	}
	for ci, commit := range b.scan.GetCommits() {
		if ci >= len(b.commitOwner) || b.commitOwner[ci] < 0 {
			continue
		}
		for _, path := range commit.GetPaths() {
			for _, k := range want[path] {
				if cards[k].task == b.commitOwner[ci] && len(cards[k].commits) < noteCommits {
					if n := len(cards[k].commits); n == 0 || cards[k].commits[n-1] != ci {
						cards[k].commits = append(cards[k].commits, ci)
					}
				}
			}
		}
	}
	g.noteCards = cards
	g.noteAt = make(map[int32]int, len(cards))
	for i, c := range cards {
		g.noteAt[c.node] = i
	}
	// The saved notes apply in their order, up to the bound, each to a card that changed through
	// the task that the note names.
	for _, note := range b.in.Notes {
		at, known := g.byID[note.Item]
		if !known || note.Note == "" || len(g.cardNote) >= MaxChangeNotes {
			continue
		}
		if task, ok := g.noteTask(at); ok && g.work[task].TaskID == note.TaskID {
			if g.cardNote == nil {
				g.cardNote = map[int32]string{}
			}
			g.cardNote[at] = note.Note
		}
	}
}

// noteTask returns the task through which a card that may carry a note changed: a chosen
// candidate, or an area that holds changed cards of a task.
func (g *Graph) noteTask(at int32) (int32, bool) {
	if i, ok := g.noteAt[at]; ok {
		return g.noteCards[i].task, true
	}
	if g.n[at].kind == kindArea && g.nnote[at] >= 0 {
		return g.nnote[at], true
	}
	return -1, false
}

// ChangeNoteTarget resolves a reference of the agent to a card that may carry a note, or says why
// the reference names none.
func (g *Graph) ChangeNoteTarget(reference string) (NoteTarget, string) {
	at := g.resolve(reference)
	if at < 0 {
		// A route may also be named as it reads on its card, such as GET /orders.
		for _, c := range g.noteCards {
			if n := g.n[c.node]; n.kind == kindEndpoint && strings.EqualFold(n.label, strings.TrimSpace(reference)) {
				at = c.node
				break
			}
		}
	}
	if at < 0 {
		return NoteTarget{}, noteNoCard
	}
	task, ok := g.noteTask(at)
	if !ok {
		if g.noteTests[at] {
			return NoteTarget{}, noteTest
		}
		return NoteTarget{}, noteNoCard
	}
	path := g.n[at].path
	if i, ok := g.noteAt[at]; ok {
		path = g.noteCards[i].path
	}
	w := g.work[task]
	return NoteTarget{Item: g.n[at].id, Path: path, TaskID: w.TaskID, g: g, at: at, task: w}, ""
}

// ChangeNoteProgress counts the notes that the cards carry, and how many the job asks for: three,
// or every candidate when fewer changed.
func (g *Graph) ChangeNoteProgress() (done, wanted int) {
	return len(g.cardNote), min(MinChangeNotes, len(g.noteCards))
}

// ChangeNotes are the applied notes by the identifier of their card.
func (g *Graph) ChangeNotes() map[string]string {
	out := make(map[string]string, len(g.cardNote))
	for at, note := range g.cardNote {
		out[g.n[at].id] = note
	}
	return out
}

// PendingChangeNotes lists the candidates without a note, the newest task first.
func (g *Graph) PendingChangeNotes(limit int) ([]PendingNote, int) {
	var out []PendingNote
	total := 0
	commits := g.scan.GetCommits()
	for _, c := range g.noteCards {
		if g.cardNote[c.node] != "" {
			continue
		}
		total++
		if len(out) >= limit {
			continue
		}
		w := g.work[c.task]
		p := PendingNote{Item: g.n[c.node].id, Path: c.path, Label: g.n[c.node].label, Change: c.what,
			Task: strings.TrimSpace(w.Label + " " + w.Title), Done: w.Done}
		seen := map[string]bool{c.path: true}
		for _, ci := range c.commits {
			hash := commits[ci].GetHash()
			if len(hash) > 12 {
				hash = hash[:12]
			}
			p.Commits = append(p.Commits, hash)
			for _, path := range commits[ci].GetPaths() {
				if !seen[path] && len(p.Touched) < noteTouched {
					seen[path] = true
					p.Touched = append(p.Touched, path)
				}
			}
		}
		out = append(out, p)
	}
	return out, total
}

// commitSpans returns the lines that one listed commit changed in path, or nil without evidence.
func (b *builder) commitSpans(commit int, path string) []uint32 {
	commits := b.scan.GetCommits()
	if commit < 0 || commit >= len(commits) {
		return nil
	}
	for _, l := range commits[commit].GetLines() {
		if l.GetPath() == path {
			return l.GetSpans()
		}
	}
	return nil
}

// changedRoutes returns the routes of one changed file whose handler the given lines touch. A route
// counts only when its handler is a definition of that file with its lines, and the spans overlap
// those lines; a route without such evidence is never marked.
func (b *builder) changedRoutes(file int32, path string, spans []uint32) []int32 {
	g := b.g
	if len(spans) < 2 {
		return nil
	}
	fi, ok := g.pathFile[path]
	if !ok {
		return nil
	}
	symbols := g.scan.GetFiles()[fi].GetSymbols()
	var out []int32
	for _, kid := range g.kids[file] {
		n := g.n[kid]
		if n.kind != kindEndpoint {
			continue
		}
		ep := g.scan.GetEndpoints()[n.ref]
		if ep.GetPath() != path || ep.GetSymbol() == "" {
			continue
		}
		first, last := uint32(0), uint32(0)
		for _, s := range symbols {
			if s.GetName() == ep.GetSymbol() || s.GetReceiver()+"."+s.GetName() == ep.GetSymbol() {
				first, last = s.GetLine(), s.GetEndLine()
				break
			}
		}
		if first == 0 || last < first {
			continue
		}
		for i := 0; i+1 < len(spans); i += 2 {
			if spans[i] <= last && spans[i+1] >= first {
				out = append(out, kid)
				break
			}
		}
	}
	return out
}

// The patterns of the check of a note.
var (
	// noteSentenceEnd ends a sentence: a stop before a capital letter, or at the end.
	noteSentenceEnd = regexp.MustCompile(`[.!?](\s+[A-Z]|\s*$)`)
	// noteCall is a name directly followed by an opening bracket, as code calls a function.
	noteCall = regexp.MustCompile(`[A-Za-z0-9_]\(`)
	// noteSecrets are the shapes of keys, tokens and passwords that a note never holds.
	noteSecrets = []*regexp.Regexp{
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY`),
		regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|glpat-[A-Za-z0-9_-]{16,}|sk-[A-Za-z0-9_-]{16,}|xox[abprs]-[A-Za-z0-9-]{8,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{30,})`),
		regexp.MustCompile(`(?i)\b(?:password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key)\s*[:=]\s*\S`),
		regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s/:@]+:[^\s/@]+@`),
	}
	// noteCode are pieces of program text that plain sentences do not hold.
	noteCode = []string{"`", "{", "}", ";", "=>", ":=", "==", "!=", "&&", "||", "->", "</", "/>", "#include", "$("}
)

// fold lowers a text and keeps only its letters and digits, single spaces between them.
func fold(text string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// copies reports whether a note repeats a text of the task: the same words, or one holding the
// other when the shorter one is long enough to be more than a phrase.
func copies(note, text string) bool {
	a, b := fold(note), fold(text)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	const phrase = 24
	return len(b) >= phrase && strings.Contains(a, b) || len(a) >= phrase && strings.Contains(b, a)
}

// CheckChangeNote returns why a note does not fit its card, or "" when it does. The caller has
// cleaned the note, and refuses a note that another card carries.
func CheckChangeNote(t NoteTarget, note string) string {
	note = strings.TrimSpace(note)
	switch {
	case note == "":
		return "The note is empty. Say in one or two plain sentences what changed on this card and why the task needed it."
	case len(note) > MaxNoteBytes:
		return "The note is too long. Keep it to one or two sentences of at most 300 bytes."
	case len(strings.Fields(note)) < minNoteWords:
		return "The note is too short. Say in at least six words what changed on this card and why the task needed it."
	case len(noteSentenceEnd.FindAllStringIndex(note, -1)) > 2:
		return "The note holds more than two sentences. Keep it to one or two."
	}
	for _, piece := range noteCode {
		if strings.Contains(note, piece) {
			return "The note quotes source. Say in plain words what changed on this card."
		}
	}
	if noteCall.MatchString(note) {
		return "The note quotes source. Say in plain words what changed on this card."
	}
	for _, secret := range noteSecrets {
		if secret.MatchString(note) {
			return "The note holds what looks like a key, a token or a password. Leave every secret out."
		}
	}
	for _, text := range []string{t.task.Done, t.task.Summary, t.task.Goal, t.task.Asked, t.task.Title} {
		if copies(note, text) {
			return "The note copies the words of the task. Say what changed on this card in particular and why the task needed it."
		}
	}
	if t.g == nil {
		return ""
	}
	if path := t.g.outsidePath(t.at, note); path != "" {
		return "The note names " + path + ", which lies outside this card. Name only this card's own file and routes."
	}
	return ""
}

// outsidePath returns the first word of a note that names a file, a folder or an address outside
// the card, or "".
func (g *Graph) outsidePath(at int32, note string) string {
	g.namesOnce.Do(g.collectNames)
	own := map[string]bool{}
	if p := g.n[at].path; p != "" {
		own[strings.ToLower(p)] = true
		own[strings.ToLower(baseOf(p))] = true
	}
	for i := g.pre[at]; i < g.end[at]; i++ {
		if n := g.n[g.byPre[i]]; n.kind == kindEndpoint {
			ep := g.scan.GetEndpoints()[n.ref]
			own[strings.ToLower(ep.GetAddress())] = true
		}
	}
	for _, word := range strings.Fields(note) {
		word = strings.Trim(word, `"'()[]<>,.;:!?`)
		lower := strings.ToLower(word)
		if word == "" || own[lower] || own[strings.TrimSuffix(lower, "/")] {
			continue
		}
		switch {
		case strings.Contains(word, "://"):
			return word
		case strings.ContainsAny(word, `/\`):
			last := word[strings.LastIndexAny(word, `/\`)+1:]
			if strings.HasPrefix(word, "/") || strings.HasPrefix(word, "./") || strings.HasPrefix(word, "../") ||
				strings.HasPrefix(word, "~") || strings.Count(word, "/") >= 2 || strings.Contains(word, `\`) ||
				extensionOf(last) != "" || g.dirNames[strings.TrimSuffix(lower, "/")] {
				return word
			}
			if _, file := g.pathFile[word]; file {
				return word
			}
		case g.baseNames[lower]:
			return word
		}
	}
	return ""
}

// collectNames gathers the folders and the file names of the scan, for the check of notes.
func (g *Graph) collectNames() {
	g.dirNames, g.baseNames = map[string]bool{}, map[string]bool{}
	for _, f := range g.scan.GetFiles() {
		path := strings.ToLower(f.GetPath())
		g.baseNames[baseOf(path)] = true
		for i := strings.IndexByte(path, '/'); i > 0; i = nextSlash(path, i) {
			g.dirNames[path[:i]] = true
		}
	}
}

// nextSlash returns the index of the next slash after i, or -1.
func nextSlash(path string, i int) int {
	if j := strings.IndexByte(path[i+1:], '/'); j >= 0 {
		return i + 1 + j
	}
	return -1
}

// NoteKey is what makes two notes the same: their words in lower case, without punctuation.
func NoteKey(note string) string { return fold(note) }
