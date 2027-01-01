package repositoryimport

import (
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// AssignDiscovery describes the work left by a pinned scan. Architecture
// is a deterministic machine job. Only unresolved questions need a scout.
func AssignDiscovery(inv *web.RepositoryInventory, parts []string) {
	if inv == nil {
		return
	}
	if inv.Discovery == nil {
		inv.Discovery = new(web.ImportDiscovery)
	}
	d := inv.Discovery
	d.Assignments = nil
	d.WaitForScope = false
	selected := func(name string) bool { return len(parts) == 0 || slices.Contains(parts, name) }
	missing := map[string]string{}
	incomplete := inv.Partial || len(inv.Components) == 0 || len(d.Facts) == 0
	for _, c := range inv.Components {
		if c.GetName() == "" {
			incomplete = true
			continue
		}
		if c.ScreensPartial {
			missing["interface"] = "Identify the screens outside the confirmed inventory."
		}
		if c.TestsPartial {
			missing["tests"] = "Check the partially scanned tests."
		}
		for _, sub := range c.Subpaths {
			if sub.GetScreensPartial() {
				missing["interface"] = "Identify the screens outside the confirmed inventory."
			}
			if sub.GetTestsPartial() {
				missing["tests"] = "Check the partially scanned tests."
			}
		}
	}
	// Match the question category, never the user-supplied path. In
	// particular a conflicting lockfile may be under a folder named tests.
	for _, q := range d.Questions {
		part := "dependencies"
		switch {
		case strings.HasPrefix(q, "Check the committed test settings"), strings.HasPrefix(q, "Confirm the changed test definition"), strings.HasPrefix(q, "The committed test settings"):
			part = "tests"
		case strings.HasPrefix(q, "Choose the package manager"), strings.HasPrefix(q, "Confirm the package settings"):
		default:
			incomplete = true
			continue
		}
		if missing[part] == "" {
			missing[part] = q
		}
	}
	if incomplete {
		missing["products"] = "Identify product boundaries outside the confirmed source inventory."
		missing["interface"] = "Identify the screens missing from the bounded inventory."
		missing["tests"] = "Locate the unscanned test definitions."
		missing["dependencies"] = "Check the unscanned package manifests."
	}
	for _, part := range []string{"products", "dependencies", "interface", "tests", "architecture"} {
		if part != "products" && !selected(part) && !(part == "dependencies" && (selected("tests") || selected("interface"))) {
			continue
		}
		assignment := &web.ImportDiscoveryAssignment{Part: part, State: "reported", Detail: missing[part]}
		if part == "architecture" || assignment.Detail != "" {
			assignment.State = "pending"
		}
		if part == "products" && len(inv.Components) == 1 && len(inv.Components[0].GetSubpaths()) == 0 && assignment.State == "reported" {
			assignment.SingleProduct = true
		}
		d.Assignments = append(d.Assignments, assignment)
	}
	// The map starts independently. A single unambiguous product can go
	// directly to the owner's scope selection without a discovery turn.
	d.WaitForScope = len(parts) == 0 && d.Assignments[0].SingleProduct && !slices.ContainsFunc(d.Assignments, func(a *web.ImportDiscoveryAssignment) bool {
		return a.Part != "architecture" && a.State != "reported"
	})
}
