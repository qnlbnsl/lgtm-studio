package graph

import (
	"strings"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// Components walks the corrected ancestry of every matching file. Two folders
// can have the same path in different areas. Only the actual parent is marked.
// Limit file and folder identifiers to this page, even for a whole subtree.
func (g *Graph) Components(board *lgtmv1.ArchitectureBoard, paths []string) []*lgtmv1.ArchitectureComponentPlacement {
	visible := make(map[string]bool)
	for _, group := range [][]*lgtmv1.ArchitectureCard{board.Cards, board.UsedBy, board.Uses} {
		for _, card := range group {
			visible[card.Id] = true
		}
	}
	out := make([]*lgtmv1.ArchitectureComponentPlacement, len(paths))
	wanted := make(map[string][]int)
	seen := make([]map[int32]bool, len(paths))
	for i, path := range paths {
		out[i] = new(lgtmv1.ArchitectureComponentPlacement)
		wanted[path] = append(wanted[path], i)
		seen[i] = make(map[int32]bool)
	}
	// Look up only whole path segments. Walking in scan order keeps labels
	// stable across pages and avoids one full scan per component.
	for _, file := range g.fileNode {
		if file < 0 {
			continue
		}
		path := g.n[file].path
		group := importpaths.Group(path)
		for {
			for _, i := range wanted[path] {
				for x := file; x > 0; x = g.parent[x] {
					n := g.n[x]
					if n.kind != kindArea && !visible[n.id] {
						continue
					}
					if seen[i][x] {
						break
					}
					seen[i][x] = true
					out[i].ItemIds = append(out[i].ItemIds, n.id)
					if n.kind == kindArea && out[i].AreaLabel == "" {
						out[i].AreaLabel = n.label
					}
				}
			}
			// A nested scanner group never contributes to the direct files above it.
			if path == group {
				break
			}
			if cut := strings.LastIndexByte(path, '/'); cut >= 0 {
				path = path[:cut]
			} else {
				path = group
			}
		}
	}
	return out
}
