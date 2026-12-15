package addons

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

// Materialize the registry and reconcile layouts in one pass per catalog
// change. Hidden contributions stay registered so their positions survive.
func homeSnapshot(catalog *webv1.AddonCatalog, saved []*webv1.CommandCenter) *webv1.CommandCenters {
	out := new(webv1.CommandCenters)
	registry := make(map[string]*webv1.WidgetEntry)
	for _, a := range catalog.GetAddons() {
		if a.GetInstalled() == nil || a.SampleOnly || a.Id == "studio" || a.Id == "own" {
			continue
		}
		for _, w := range a.Manifest.GetProvides().GetWidgets() {
			if w == nil || len(w.Sizes) == 0 {
				continue
			}
			key := a.Id + "/" + w.Id
			if a.Shipped && a.Id == "studio-"+w.Id {
				key = "studio/" + w.Id
			}
			if w.View == nil {
				if key != "studio/needs-attention" && key != "studio/recommendations" {
					continue
				}
			} else if !slices.Contains(a.Manifest.May, w.View.From+".read") ||
				!slices.Contains([]string{"agents", "requests", "projects", "sprints", "tasks", "runs", "usage"}, w.View.From) {
				continue
			}
			if registry[key] != nil {
				continue
			}
			entry := &webv1.WidgetEntry{
				Key: key, Name: w.Name, AddonId: proto.String(a.Id), From: a.Manifest.Name,
				Sizes: slices.Clone(w.Sizes), Size: w.Size, View: proto.CloneOf(w.View), Available: a.Installed.Effective == "on",
			}
			out.Widgets = append(out.Widgets, entry)
			registry[key] = entry
		}
	}

	previous := make(map[string]*webv1.CommandCenter)
	for _, c := range saved {
		previous[c.GetKey()] = c
	}
	add := func(c *webv1.CommandCenter) {
		// Catalog metadata is authoritative. Save only the person's scope
		// and arrangements, including an intentionally empty dashboard.
		if prev := previous[c.Key]; prev.GetSeeded() {
			c.Scope = proto.CloneOf(prev.Scope)
			c.Placements = prev.Placements
		} else if !c.Shown {
			return // First enablement, not installation, seeds the tab.
		}
		c.Seeded = true
		if c.Scope == nil || c.Key == "default" {
			c.Scope = &webv1.CommandCenterScope{}
		}
		var reconciled []*webv1.WidgetPlacement
		placed := make(map[string]bool)
		for _, p := range c.Placements {
			w := registry[p.GetWidget()]
			if w == nil || placed[p.Widget] {
				continue
			}
			placed[p.Widget] = true
			placement := &webv1.WidgetPlacement{Widget: p.Widget, Size: nearestHomeSize(p.Size, w)}
			if validDimensions(p, w) {
				placement.Columns, placement.Height = p.Columns, p.Height
			}
			reconciled = append(reconciled, placement)
		}
		c.Placements = reconciled
		out.Centers = append(out.Centers, c)
	}
	add(&webv1.CommandCenter{Key: "default", Name: "Default", Origin: "studio", Shown: true,
		Placements: []*webv1.WidgetPlacement{
			{Widget: "studio/needs-attention", Size: "L"}, {Widget: "studio/waiting-on-you", Size: "M"},
			{Widget: "studio/coming-up", Size: "M"}, {Widget: "studio/recommendations", Size: "M"},
		},
	})
	for _, a := range catalog.GetAddons() {
		if a.GetInstalled() == nil || a.SampleOnly || a.Id == "studio" || a.Id == "own" {
			continue
		}
		for _, seed := range a.Manifest.GetProvides().GetCenters() {
			c := &webv1.CommandCenter{
				Key: a.Id + "/" + seed.Id, Name: seed.Name, Origin: "addon", By: a.Manifest.By,
				Shown: a.Installed.Effective == "on",
				Scope: &webv1.CommandCenterScope{Kinds: slices.Clone(seed.Scope.GetKinds())},
			}
			for _, p := range seed.Widgets {
				key := p.Widget
				if !strings.Contains(key, "/") {
					key = a.Id + "/" + key
				}
				c.Placements = append(c.Placements, &webv1.WidgetPlacement{Widget: key, Size: p.Size})
			}
			add(c)
		}
	}
	for _, c := range saved {
		if c.GetOrigin() == "person" && strings.HasPrefix(c.Key, "own/") {
			add(&webv1.CommandCenter{Key: c.Key, Name: c.Name, By: "you", Origin: "person", Shown: true})
		}
	}
	return out
}

func nearestHomeSize(size string, w *webv1.WidgetEntry) string {
	if size == "" {
		return w.Size
	}
	order := []string{"S", "M", "L"}
	best, distance := w.Size, 4
	at := slices.Index(order, size)
	for n, candidate := range order {
		gap := n - at
		if gap < 0 {
			gap = -gap
		}
		if gap < distance && slices.Contains(w.Sizes, candidate) {
			best, distance = candidate, gap
		}
	}
	return best
}

func validHomeScope(scope *webv1.CommandCenterScope) bool {
	ids := scope.GetRepositoryIds()
	if len(ids) > 512 {
		return false
	}
	seen := make(map[string]bool)
	for _, id := range ids {
		if id == "" || len(id) > 128 || strings.TrimSpace(id) != id || strings.IndexFunc(id, unicode.IsControl) >= 0 || seen[id] {
			return false
		}
		seen[id] = true
	}
	seen = make(map[string]bool)
	for _, k := range scope.GetKinds() {
		if seen[k] || !slices.Contains([]string{"question", "approval", "failed", "merge"}, k) {
			return false
		}
		seen[k] = true
	}
	return true
}

func saveCenter(catalog *webv1.AddonCatalog, saved []*webv1.CommandCenter, c *webv1.CommandCenter) ([]*webv1.CommandCenter, error) {
	snapshot := homeSnapshot(catalog, saved)
	for _, old := range snapshot.Centers {
		if old.Key != c.GetKey() {
			continue
		}
		if !old.Shown {
			return nil, refused("Turn on the dashboard before editing it.")
		}
		if !validHomeScope(c.Scope) || (old.Key == "default" && (len(c.Scope.GetRepositoryIds()) != 0 || len(c.Scope.GetKinds()) != 0)) {
			return nil, bad("The command center scope is invalid.")
		}
		registry := make(map[string]*webv1.WidgetEntry)
		for _, w := range snapshot.Widgets {
			registry[w.Key] = w
		}
		var placements []*webv1.WidgetPlacement
		for _, p := range c.Placements {
			w := registry[p.GetWidget()]
			if w == nil || !slices.Contains(w.Sizes, p.Size) || !validDimensions(p, w) {
				return nil, bad("The widget or size is unavailable.")
			}
			if !w.Available && !slices.ContainsFunc(old.Placements, func(prev *webv1.WidgetPlacement) bool { return proto.Equal(prev, p) }) {
				return nil, bad("Turn on the widget’s add-on before placing it.")
			}
			delete(registry, p.Widget)
			placements = append(placements, proto.CloneOf(p))
		}
		old.Placements = placements
		old.Scope = &webv1.CommandCenterScope{RepositoryIds: slices.Clone(c.Scope.GetRepositoryIds()), Kinds: slices.Clone(c.Scope.GetKinds())}
		return snapshot.Centers, nil
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("This command center was not found."))
}

func createCenter(catalog *webv1.AddonCatalog, saved []*webv1.CommandCenter, name, key string) ([]*webv1.CommandCenter, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 24 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return nil, bad("Use a name of 1 to 24 characters.")
	}
	key = "own/" + strings.TrimPrefix(key, "own/")
	centers := homeSnapshot(catalog, saved).Centers
	for _, c := range centers {
		if c.Key == key || strings.EqualFold(c.Name, name) {
			return nil, connect.NewError(connect.CodeAlreadyExists, errors.New("A command center with this name already exists."))
		}
	}
	return append(centers, &webv1.CommandCenter{
		Key: key, Name: name, By: "you", Origin: "person", Shown: true, Seeded: true,
		Scope: &webv1.CommandCenterScope{},
	}), nil
}

func deleteCenter(saved []*webv1.CommandCenter, key string) ([]*webv1.CommandCenter, error) {
	if !strings.HasPrefix(key, "own/") {
		return nil, refused("Only personal command centers can be deleted.")
	}
	for i, c := range saved {
		if c.GetKey() == key && c.Origin == "person" {
			return slices.Delete(slices.Clone(saved), i, i+1), nil
		}
	}
	return nil, connect.NewError(connect.CodeNotFound, errors.New("This command center was not found."))
}

// Widths between presets use the largest layout that fits. A disabled or
// removed preset cannot make its widget smaller than its published minimum.
func validDimensions(p *webv1.WidgetPlacement, w *webv1.WidgetEntry) bool {
	if p.Height != 0 && (p.Height < 152 || p.Height > 1200) {
		return false
	}
	if p.Columns == 0 {
		return true
	}
	if p.Columns > 12 {
		return false
	}
	for _, preset := range []struct {
		size  string
		width uint32
	}{{"L", 12}, {"M", 6}, {"S", 3}} {
		if p.Columns >= preset.width && slices.Contains(w.Sizes, preset.size) {
			return p.Size == preset.size
		}
	}
	return false
}
