package graph

import (
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Short names of the kinds of a correction.
const (
	correctRename   = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME
	correctDescribe = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_DESCRIBE
	correctMove     = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_MOVE
	correctStatus   = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_STATUS
	correctAddLink  = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_ADD_LINK
	correctHideLink = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_HIDE_LINK
	correctNote     = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_NOTE
	correctDismiss  = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_DISMISS
	correctSaveFlow = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_SAVE_FLOW
	correctFlowStep = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_EDIT_FLOW_STEP
	correctTourStop = lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_EDIT_TOUR_STOP
)

// readCorrections copies the corrections of the person and puts them in the order in which they
// were made, so that a later correction of the same item wins.
func (b *builder) readCorrections() {
	g := b.g
	for _, c := range b.in.Corrections {
		if c != nil {
			g.corrections = append(g.corrections, proto.Clone(c).(*lgtmv1.ArchitectureCorrection))
		}
	}
	sort.SliceStable(g.corrections, func(x, y int) bool {
		cx, cy := g.corrections[x], g.corrections[y]
		tx, ty := cx.GetCreatedAt().AsTime(), cy.GetCreatedAt().AsTime()
		if !tx.Equal(ty) {
			return tx.Before(ty)
		}
		return cx.GetId() < cy.GetId()
	})
	b.applied = make([]bool, len(g.corrections))
}

// areaReference returns the area that a reference names, -1 for the system, or -2.
func (b *builder) areaReference(reference string) int32 {
	reference = strings.TrimSpace(reference)
	if reference == "sys" {
		return -1
	}
	if a, ok := b.g.areaByID[strings.TrimPrefix(reference, "a:")]; ok {
		return a
	}
	return -2
}

// moveBeforeLayout applies the corrections that move an area or a file. They change where items
// hang, so they run before the items are made.
func (b *builder) moveBeforeLayout() {
	g := b.g
	for i, c := range g.corrections {
		if c.GetKind() != correctMove {
			continue
		}
		target := b.areaReference(c.GetToItemId())
		if target == -2 {
			continue
		}
		if moved := b.areaReference(c.GetItemId()); moved >= 0 {
			// An area cannot move into itself, and areas nest at most three levels.
			inside := false
			for p := target; p >= 0; p = g.areas[p].parent {
				if p == moved {
					inside = true
				}
			}
			height := 1
			for j := range g.areas {
				for p, d := int32(j), 1; p >= 0; p, d = g.areas[p].parent, d+1 {
					if p == moved && d > height {
						height = d
					}
				}
			}
			depth := 0
			if target >= 0 {
				depth = g.areas[target].depth
			}
			if inside || depth+height > maxAreaDepth {
				continue
			}
			g.areas[moved].parent = target
			setAreaDepths(g.areas)
			b.applied[i] = true
			continue
		}
		if target < 0 {
			continue
		}
		path := strings.TrimPrefix(strings.TrimSpace(c.GetItemId()), "f:")
		if fi, ok := g.pathFile[path]; ok && g.areaOf[fi] >= 0 {
			b.override[fi] = target
			b.applied[i] = true
		}
	}
}

// moveFolders applies the corrections that move a folder of a large area. A folder exists only
// after the items are made, so the build makes the items once more when a folder moved.
func (b *builder) moveFolders() bool {
	g := b.g
	moved := false
	for i, c := range g.corrections {
		if c.GetKind() != correctMove || b.applied[i] {
			continue
		}
		target := b.areaReference(c.GetToItemId())
		at := g.resolve(c.GetItemId())
		if target < 0 || at < 0 || g.n[at].kind != kindFolder {
			continue
		}
		var walk func(int32)
		walk = func(n int32) {
			if g.n[n].kind == kindFile {
				b.override[g.n[n].ref] = target
				return
			}
			for _, k := range g.kids[n] {
				walk(k)
			}
		}
		walk(at)
		b.applied[i] = true
		moved = true
	}
	return moved
}

// correctItems applies the corrections that change one item: its name, its sentence, its status
// and its notes. A correction whose item is gone stays listed and is not applied.
func (b *builder) correctItems() {
	g := b.g
	g.corrNodes = make([][2]int32, len(g.corrections))
	for i, c := range g.corrections {
		at, to := g.resolve(c.GetItemId()), g.resolve(c.GetToItemId())
		g.corrNodes[i] = [2]int32{at, to}
		text := strings.TrimSpace(c.GetText())
		switch c.GetKind() {
		case correctMove:
			if b.applied[i] && at >= 0 {
				g.n[at].flags |= flagCorrected
			}
		case correctRename:
			if at >= 0 && text != "" {
				g.n[at].label, g.n[at].by = text, byPerson
				g.n[at].flags |= flagCorrected
				b.applied[i] = true
			}
		case correctDescribe:
			if at >= 0 && text != "" {
				g.n[at].summary, g.n[at].by = text, byPerson
				g.n[at].flags |= flagCorrected
				b.applied[i] = true
			}
		case correctStatus:
			if at >= 0 && c.GetStatus() != statusNone && int(c.GetStatus()) < statusCount {
				var set func(int32)
				set = func(n int32) {
					g.n[n].status = c.GetStatus()
					for _, k := range g.kids[n] {
						set(k)
					}
				}
				set(at)
				g.n[at].flags |= flagCorrected
				b.applied[i] = true
			}
		case correctNote:
			if at >= 0 && text != "" {
				g.notes[at] = append(g.notes[at], text)
				b.applied[i] = true
			}
		}
	}
}

// correctLinks applies the corrections that state a connection or hide connections.
func (b *builder) correctLinks() {
	g := b.g
	for i, c := range g.corrections {
		at, to := g.corrNodes[i][0], g.corrNodes[i][1]
		if at < 0 || to < 0 || at == to {
			continue
		}
		switch c.GetKind() {
		case correctAddLink:
			g.stated = append(g.stated, stated{reason: strings.TrimSpace(c.GetText()), person: true})
			b.link(at, to, uint8(c.GetLinkKind()), 0, 0, int32(len(g.stated)-1), edgeInferred)
			b.applied[i] = true
		case correctHideLink:
			kept := g.edges[:0]
			for _, e := range g.edges {
				if g.holds(at, e.from) && g.holds(to, e.to) {
					continue
				}
				kept = append(kept, e)
			}
			g.edges = kept
			b.applied[i] = true
		}
	}
	for i, c := range g.corrections {
		c.Applied = b.applied[i]
		c.NeedsReview = false
		if c.Applied && c.GetSignature() != "" {
			if at := g.resolve(c.GetItemId()); at >= 0 {
				_, now := g.fingerprintOf(at)
				c.NeedsReview = now != "" && now != c.GetSignature()
			}
		}
	}
}

// StepAt finds the step that a correction of a flow or of the tour changes, in the items of the steps
// in order. It is the step at the position of the correction when that step still shows the item, or
// else the only step that shows the item. It returns -1 when no step or more than one fits.
func StepAt[T comparable](items []T, position uint32, item T) int {
	if int(position) < len(items) && items[position] == item {
		return int(position)
	}
	found := -1
	for i, one := range items {
		if one == item {
			if found >= 0 {
				return -1
			}
			found = i
		}
	}
	return found
}

// editFlow applies the corrections of the person that change steps of one flow. A step that shows
// another item is drawn again, with the step after it, so that both say how they are reached. A
// correction whose step is gone stays listed and is not applied.
func (b *builder) editFlow(r *router, flow *lgtmv1.ArchitectureFlow, nodes []int32) {
	g := b.g
	if len(nodes) != len(flow.GetSteps()) {
		return
	}
	for _, c := range g.corrections {
		if c.GetKind() != correctFlowStep || c.GetFlowId() != flow.GetId() {
			continue
		}
		from, to := g.resolve(c.GetItemId()), g.resolve(c.GetToItemId())
		if strings.TrimSpace(c.GetToItemId()) == "" {
			to = from
		}
		if from < 0 || to <= 0 {
			continue
		}
		at := StepAt(nodes, c.GetStep(), from)
		if at < 0 {
			continue
		}
		note := strings.TrimSpace(c.GetText())
		if to == from {
			flow.Steps[at].Note = note
		} else {
			nodes[at] = to
			flow.Steps[at] = b.flowStep(r, nodes[:at], to, note)
			if at+1 < len(nodes) {
				// The step after keeps the mark of a correction that changed it before.
				mark := flow.Steps[at+1].GetCorrectionId()
				flow.Steps[at+1] = b.flowStep(r, nodes[:at+1], nodes[at+1], flow.Steps[at+1].GetNote())
				flow.Steps[at+1].CorrectionId = mark
			}
		}
		flow.Steps[at].CorrectionId = c.GetId()
		c.Applied = true
	}
}

// editTour applies the corrections of the person that change stops of the tour.
func (b *builder) editTour(tour []*lgtmv1.ArchitectureTourStop) {
	g := b.g
	nodes := make([]int32, len(tour))
	for i, stop := range tour {
		nodes[i] = g.resolve(stop.GetItemId())
	}
	for _, c := range g.corrections {
		if c.GetKind() != correctTourStop {
			continue
		}
		item := g.resolve(c.GetItemId())
		if item < 0 {
			continue
		}
		at := StepAt(nodes, c.GetStep(), item)
		if at < 0 {
			continue
		}
		if title := strings.TrimSpace(c.GetTitle()); title != "" {
			tour[at].Title = title
		}
		tour[at].Note = strings.TrimSpace(c.GetText())
		tour[at].CorrectionId = c.GetId()
		c.Applied = true
	}
}
