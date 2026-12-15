package addons

import (
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Check placements against the same dependency revisions as the activation
// plan. A dependency need alone does not prove a widget or size still exists.
func (d *state) validateWidgets(m *web.Manifest) error {
	for _, center := range m.GetProvides().GetCenters() {
		seen := map[string]bool{}
		for _, placement := range center.Widgets {
			if seen[placement.Widget] {
				return refused("A dashboard places the same widget more than once.")
			}
			seen[placement.Widget] = true
			provider, key, qualified := strings.Cut(placement.Widget, "/")
			source := m
			switch {
			case !qualified:
				key = placement.Widget
			case provider == "studio":
				a := d.find("studio-" + key)
				if !a.GetShipped() {
					return refused("The dashboard needs a Studio widget that is unavailable.")
				}
				source = a.Manifest
			default:
				if !slices.ContainsFunc(m.Needs, func(n *web.AddonNeed) bool { return n.Id == provider }) {
					return refused("A dashboard widget comes from an undeclared dependency.")
				}
				a := d.find(provider)
				if a == nil || a.Shipped {
					return refused("A dashboard widget requires an unavailable add-on.")
				}
				source = a.Manifest
			}
			if !slices.ContainsFunc(source.GetProvides().GetWidgets(), func(w *web.ManifestWidget) bool {
				return w.Id == key && slices.Contains(w.Sizes, placement.Size)
			}) {
				return refused("A dashboard refers to an unavailable widget or size.")
			}
		}
	}
	return nil
}
