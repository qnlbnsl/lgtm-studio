package board

import webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

// The inventory is the denominator. A retained component counts once, and
// only when every assignment that names it has verified its saved demo.
type componentProgress struct {
	inventory, saved, missing map[string]bool
	selected, complete        bool
}

func newComponentProgress() componentProgress {
	return componentProgress{inventory: map[string]bool{}, saved: map[string]bool{}, missing: map[string]bool{}, complete: true}
}

func pendingComponents(sprint string, stale bool) *webv1.ImportProgressPart {
	return &webv1.ImportProgressPart{SprintId: sprint, Capability: webv1.ImportPart_IMPORT_PART_INTERFACE,
		InventoryPending: true, AcceptanceStale: stale, ComponentsRecorded: measure(0, 0, false), ComponentsVerified: measure(0, 0, false)}
}

func (p *componentProgress) add(out *webv1.GetImportProgressResponse, extras *webv1.ImportExtras, sprint string, ids []string, sources map[string]string, verified map[string]bool, stale bool) {
	const kind = webv1.ImportPart_IMPORT_PART_INTERFACE
	p.selected = true
	if len(ids) == 0 {
		p.complete = false
		out.Parts = append(out.Parts, pendingComponents(sprint, stale))
	}
	for _, id := range ids {
		dir, ok := sources[id]
		owner := progressComponent(extras, kind, dir)
		if !importInterfaceOwner(extras, owner) {
			continue
		}
		p.inventory[id] = true
		part := &webv1.ImportProgressPart{SprintId: sprint, ComponentId: id, Directory: dir, Capability: kind,
			Component: owner, AcceptanceStale: stale,
			ComponentsRecorded: measure(0, 1, true), ComponentsVerified: measure(0, 1, true)}
		if ok {
			p.saved[id] = true
			part.ComponentsRecorded.Count = 1
		}
		if ok && verified[id] {
			part.ComponentsVerified.Count = 1
		} else {
			p.missing[id] = true
		}
		out.Parts = append(out.Parts, part)
	}
}

func (p *componentProgress) totals(out *webv1.GetImportProgressResponse) {
	if p.selected {
		out.ComponentsRecorded = measure(len(p.saved), len(p.inventory), p.complete)
		out.ComponentsVerified = measure(len(p.inventory)-len(p.missing), len(p.inventory), p.complete)
	}
}
