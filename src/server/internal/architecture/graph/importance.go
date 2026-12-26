package graph

import (
	"sort"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Which files and routes need a description of their own. The owner decided on 2026-12-26 that an
// agent describes the important ones with care, and that every other item shows the leading
// comment of its code, or nothing beyond its real name. This replaces the brief of 2026-12-18, by
// which every file and route needed one: a map of 2,768 required descriptions was filled by a
// generator, because no agent reads that many sources.
//
// The candidates are the files of product code and the routes that they answer. The variants of a
// contract message are no candidates, because the contract's own comments explain them.
//
//  1. When the candidates are at most maxRequired, all of them are required, so a small
//     repository is described completely.
//  2. Otherwise every candidate gets a tier from the facts of the scan. The first tier holds the
//     files where a program, a server or a screen starts. The second holds the files that answer
//     requests, the files whose definitions at least manyUsers other files use, and the routes
//     that at least manyUsers places call. The third holds the rest. The last holds migrations,
//     fixtures, mocks, examples and scripts, and the code that does not ship.
//  3. Every area gets a share: areaFloor items first, or fewer when the areas are many. Then the
//     rest of the first tier follows, and what is left goes to the second tier. When a tier does
//     not fit, each area gets a part in proportion to its items of that tier. Nothing of the third
//     tier is added beyond the floor, so an area of helpers adds no filler.
//  4. Inside an area the tier decides, then an item that has an accepted description comes before
//     one that has none, then the item with more users, then the path. The second rule keeps the
//     choice while the agent works and over a refresh. Routes take at most a third of a share while
//     files are waiting, because most routes carry the comment of the contract.

const (
	// maxRequired is the most descriptions that a map asks for. One agent described about 120 items
	// of the measured map with care before it began to repeat itself, so 300 is work for a few agents.
	maxRequired = 300
	// areaFloor is the least share of an area with enough candidates.
	areaFloor = 5
	// manyUsers is how many other files must use a file, or places call a route, to make it important.
	manyUsers = 5
)

type candidate struct {
	at    int32
	tier  uint8
	users int
	route bool
}

// candidates lists the files of product code and the routes that they answer.
func (b *builder) candidates() []candidate {
	g := b.g
	files := b.scan.GetFiles()
	isCode := func(at int32) bool {
		n := &g.n[at]
		return n.file >= 0 && files[n.file].GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	}
	var all []candidate
	for i := range g.n {
		at := int32(i)
		switch g.n[at].kind {
		case kindFile:
			if isCode(at) {
				all = append(all, candidate{at: at})
			}
		case kindEndpoint:
			if isCode(at) && b.scan.GetEndpoints()[g.n[at].ref].GetKind() != linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_MESSAGE {
				all = append(all, candidate{at: at, route: true})
			}
		}
	}
	return all
}

// chooseRequired marks the files and the routes that need a description. Items in accepted have a
// description that passed the checks. It needs the statuses that describe gives. A map that no agent
// drew shows the saved descriptions of the same items and asks for none.
func (b *builder) chooseRequired(accepted map[string]bool) {
	g := b.g
	g.required = map[int32]bool{}
	all := b.candidates()
	if len(all) <= maxRequired {
		for _, c := range all {
			g.required[c.at] = true
		}
		return
	}
	files := b.scan.GetFiles()

	starts, answers, users, calls := b.standing()
	areas := map[int32][]candidate{}
	var order []int32
	for _, c := range all {
		n := &g.n[c.at]
		f := files[n.file]
		c.tier = 2
		if c.route {
			c.users = calls[b.scan.GetEndpoints()[n.ref].GetId()]
		} else {
			c.users = users[f.GetPath()]
		}
		switch {
		case excludable(f) || n.status != statusShipped:
			c.tier = 3
		case !c.route && starts[f.GetPath()]:
			c.tier = 0
		case c.users >= manyUsers || !c.route && answers[f.GetPath()]:
			c.tier = 1
		}
		area := g.areaNodeOf(c.at)
		if areas[area] == nil {
			order = append(order, area)
		}
		areas[area] = append(areas[area], c)
	}
	sort.Slice(order, func(x, y int) bool { return g.n[order[x]].id < g.n[order[y]].id })

	// The shares.
	floor := min(areaFloor, max(maxRequired/len(order), 1))
	share := map[int32]int{}
	left := maxRequired
	for _, area := range order {
		share[area] = min(floor, len(areas[area]), left)
		left -= share[area]
	}
	for tier := uint8(0); tier < 2 && left > 0; tier++ {
		// want is what an area needs to hold its items up to this tier.
		want, wanted := map[int32]int{}, 0
		for _, area := range order {
			for _, c := range areas[area] {
				if c.tier <= tier {
					want[area]++
				}
			}
			want[area] = max(want[area]-share[area], 0)
			wanted += want[area]
		}
		room := min(left, wanted)
		if room == 0 {
			continue
		}
		// The parts are rounded down, and the areas with the largest remainders get what is left.
		byRemainder := append([]int32(nil), order...)
		sort.SliceStable(byRemainder, func(x, y int) bool {
			return want[byRemainder[x]]*room%wanted > want[byRemainder[y]]*room%wanted
		})
		given := 0
		for _, area := range order {
			part := want[area] * room / wanted
			share[area] += part
			given += part
		}
		for _, area := range byRemainder[:room-given] {
			share[area]++
		}
		left -= room
	}

	for _, area := range order {
		list := areas[area]
		sort.SliceStable(list, func(x, y int) bool {
			a, c := list[x], list[y]
			if a.tier != c.tier {
				return a.tier < c.tier
			}
			if x, y := accepted[g.n[a.at].id], accepted[g.n[c.at].id]; x != y {
				return x
			}
			if a.users != c.users {
				return a.users > c.users
			}
			return g.n[a.at].id < g.n[c.at].id
		})
		taken, routes := 0, 0
		var waiting []candidate
		for _, c := range list {
			if taken == share[area] {
				break
			}
			if c.route && routes >= share[area]/3 {
				waiting = append(waiting, c)
				continue
			}
			if c.route {
				routes++
			}
			g.required[c.at] = true
			taken++
		}
		for _, c := range waiting[:min(share[area]-taken, len(waiting))] {
			g.required[c.at] = true
		}
	}
}

// standing reads from the scan what makes an item important: the files where something starts, the
// files that answer requests, the number of other files of code that use a file, and the number of
// places that call a route. A use is a use of a definition. An import counts only when it names one
// file, because an import of a Go package names every file of the package.
func (b *builder) standing() (starts, answers map[string]bool, users, calls map[string]int) {
	starts, answers, users, calls = map[string]bool{}, map[string]bool{}, map[string]int{}, map[string]int{}
	for _, e := range b.scan.GetEntryPoints() {
		starts[e.GetPath()] = true
	}
	for _, s := range b.scan.GetScreens() {
		starts[s.GetPath()] = true
	}
	for _, p := range b.scan.GetProcesses() {
		starts[p.GetEntryPath()] = true
	}
	for _, ep := range b.scan.GetEndpoints() {
		if ep.GetKind() != linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_MESSAGE {
			answers[ep.GetPath()] = true
		}
	}
	for _, c := range b.scan.GetRemoteCalls() {
		if c.GetEndpointId() != "" {
			calls[c.GetEndpointId()]++
		}
	}
	for _, f := range b.scan.GetFiles() {
		if f.GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
			continue
		}
		used := map[string]bool{}
		for _, r := range f.GetReferences() {
			used[r.GetFile()] = true
		}
		for _, i := range f.GetImports() {
			if len(i.GetFiles()) == 1 {
				used[i.GetFiles()[0]] = true
			}
		}
		delete(used, f.GetPath())
		for path := range used {
			users[path]++
		}
	}
	return starts, answers, users, calls
}
