package graph

import (
	"fmt"
	"path"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// CoverageField is the field of the problem that refuses a plan for the code it leaves outside
// every area. A refresh that keeps earlier boundaries passes over it, and the graph says it is partial.
const CoverageField = "coverage"

// MaxUnassignedPercent is the share of product code that may stay outside every area. A plan
// that leaves this share or more unassigned is refused, as Floorplan refuses a build with 10
// percent or more of its included files unassigned.
const MaxUnassignedPercent = 10

// exclusionHints are the scan's words for code that a plan may leave off the map with an ignore
// pattern. Every other file of code stays on the map, so a broad pattern cannot hide product code.
var exclusionHints = map[string]bool{"example": true, "fixture": true, "mock": true, "script": true, "migration": true}

// excludable reports whether an ignore pattern may leave a file off the map.
func excludable(f *linkv1.ArchitectureScanFile) bool {
	if f.GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
		return true
	}
	for _, h := range f.GetHints() {
		if exclusionHints[h] {
			return true
		}
	}
	return false
}

// FolderCount is a folder and how many of its files of code belong to no area.
type FolderCount struct {
	Folder string
	Files  int
}

// Completion says how far an analysis got. The same rule decides it for a submitted plan, a
// finished job, a redraw, a refresh, a late description, a retry and a reopened graph.
type Completion struct {
	// CodeFiles counts the files of product code that the map must place, Mapped those that an
	// area claims, Unassigned those that no area claims, and Excluded those that an ignore pattern
	// left off the map because the scan marks them as examples, fixtures, mocks, scripts or migrations.
	CodeFiles, Mapped, Unassigned, Excluded int
	// Folders lists the folders with unassigned code, the largest first, at most 15.
	Folders []FolderCount
	// Partial is true when the scan stopped at a limit.
	Partial bool
	// Done, Required and Review count the descriptions: accepted, needed, and needing a new look.
	// LeftOut counts the important items that the agent left without a description. Required does
	// not count them.
	Done, Required, Review, LeftOut int
}

// CoverageOK reports whether less than MaxUnassignedPercent of the product code is unassigned.
func (c Completion) CoverageOK() bool {
	return c.CodeFiles == 0 || c.Unassigned*100 < MaxUnassignedPercent*c.CodeFiles
}

// Complete reports whether the analysis explains the whole product: the areas place the code, the
// scan read every file, every important file and route has a current description, and the agent
// left few of them out.
func (c Completion) Complete() bool {
	return c.CoverageOK() && !c.Partial && c.Done >= c.Required && c.Review == 0 && c.leftFew()
}

// leftFew reports whether the agent left out at most one in ten of the important items. One item
// is always allowed, so that a small repository can be complete too.
func (c Completion) leftFew() bool {
	return c.LeftOut <= max(1, (c.Required+c.LeftOut)/10)
}

// percent formats the unassigned share with one decimal, as a person reads it.
func (c Completion) percent() string {
	if c.CodeFiles == 0 {
		return "0"
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(c.Unassigned)*100/float64(c.CodeFiles)), ".0")
}

// CoverageSentence says how much product code belongs to no area. It is empty when none does.
func (c Completion) CoverageSentence() string {
	if c.Unassigned == 0 {
		return ""
	}
	return fmt.Sprintf("%d of %d files of product code (%s%%) belong to no area.", c.Unassigned, c.CodeFiles, c.percent())
}

// FolderList names the folders with unassigned code and their counts.
func (c Completion) FolderList(most int) string {
	var parts []string
	for _, f := range c.Folders[:min(len(c.Folders), most)] {
		parts = append(parts, fmt.Sprintf("%s/ (%d)", f.Folder, f.Files))
	}
	return strings.Join(parts, ", ")
}

// Reasons says in sentences what keeps the analysis from being complete.
func (c Completion) Reasons() []string {
	var out []string
	if !c.CoverageOK() {
		out = append(out, c.CoverageSentence()+fmt.Sprintf(" At most %d%% may stay outside every area.", MaxUnassignedPercent-1))
	}
	if c.Partial {
		out = append(out, "The scan stopped at a limit, so some files of the checkout are not on the map.")
	}
	if missing := c.Required - c.Done - c.Review; missing > 0 {
		out = append(out, fmt.Sprintf("%d of %d important files and routes still have no accepted description.", missing, c.Required))
	}
	if !c.leftFew() {
		out = append(out, fmt.Sprintf("The agent left %d of %d important files and routes without a description.", c.LeftOut, c.Required+c.LeftOut))
	}
	if c.Review > 0 {
		out = append(out, fmt.Sprintf("%d files and routes changed what they offer since their description, so it needs a new look.", c.Review))
	}
	return out
}

// Sentence joins the reasons.
func (c Completion) Sentence() string { return strings.Join(c.Reasons(), " ") }

// tallyCode counts the product code of a scan by the area that each file got: a file is excluded
// when unplaced is false and inArea is false, unassigned when unplaced is true.
func tallyCode(files []*linkv1.ArchitectureScanFile, place func(i int) (onMap, unassigned bool)) Completion {
	var c Completion
	folders := map[string]int{}
	for i, f := range files {
		if f.GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
			continue
		}
		onMap, unassigned := place(i)
		switch {
		case !onMap:
			c.Excluded++
			continue
		case unassigned:
			c.Unassigned++
			dir := path.Dir(f.GetPath())
			folders[dir]++
		default:
			c.Mapped++
		}
		c.CodeFiles++
	}
	for dir, n := range folders {
		c.Folders = append(c.Folders, FolderCount{Folder: dir, Files: n})
	}
	sort.Slice(c.Folders, func(i, j int) bool {
		if c.Folders[i].Files != c.Folders[j].Files {
			return c.Folders[i].Files > c.Folders[j].Files
		}
		return c.Folders[i].Folder < c.Folders[j].Folder
	})
	if len(c.Folders) > 15 {
		c.Folders = c.Folders[:15]
	}
	return c
}

// Completion says how far the analysis of this graph got.
func (g *Graph) Completion() Completion {
	um, hasUnmapped := g.byID["a:"+unmappedID]
	c := tallyCode(g.scan.GetFiles(), func(i int) (bool, bool) {
		fn := g.fileNode[i]
		if fn < 0 {
			return false, false
		}
		return true, hasUnmapped && g.inside(um, fn)
	})
	c.Partial = g.scan.GetPartial()
	c.Done, c.Required, c.Review = g.DescriptionProgress()
	for _, state := range g.described {
		if state == describedLeft {
			c.LeftOut++
		}
	}
	return c
}
