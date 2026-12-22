package addons

import (
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestHomeBundledWidgets(t *testing.T) {
	t.Parallel()
	catalog := &webv1.AddonCatalog{Addons: builtins()}
	first := homeSnapshot(catalog, nil)
	if len(first.Widgets) != 7 || len(first.Centers) != 1 || len(first.Centers[0].Placements) != 4 {
		t.Fatal(first)
	}
	for _, w := range first.Widgets {
		if !w.Available || w.GetAddonId() == "" {
			t.Fatal(w)
		}
		if w.View != nil && (w.View.Small == nil || w.View.Medium == nil || w.View.Large == nil) {
			t.Fatal(w)
		}
	}
	catalog.Addons[0].Installed.Effective = "off"
	second := homeSnapshot(catalog, first.Centers)
	if second.Widgets[0].Available || !proto.Equal(first.Centers[0], second.Centers[0]) {
		t.Fatal(second)
	}
	user := proto.CloneOf(second.Centers[0])
	user.Placements = user.Placements[1:]
	saved, err := saveCenter(catalog, second.Centers, user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = saveCenter(catalog, saved, first.Centers[0]); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal("accepted new placement of a disabled widget", err)
	}
	catalog.Addons[0].Installed.Effective = "on"
	if c := homeSnapshot(catalog, saved).Centers[0]; !proto.Equal(c, user) {
		t.Fatal("reseeded an edited default", c)
	}
}

func TestHomeDashboardLifecycle(t *testing.T) {
	t.Parallel()
	dashboard := homeAddon("work", "Work", "", listView("agents", "Agents", "{name}", "{project}", "Role", "role"))
	dashboard.Shipped = false
	dashboard.Id = "dashboard"
	dashboard.Manifest.Provides.Centers = []*webv1.ManifestCenter{{Id: "daily", Name: "Daily", Scope: &webv1.ManifestCenterScope{Kinds: []string{"question"}}, Widgets: []*webv1.WidgetPlacement{{Widget: "work", Size: "M"}, {Widget: "studio/needs-attention", Size: "L"}}}}
	dashboard.Installed.Effective = "off"
	catalog := &webv1.AddonCatalog{Addons: append(builtins(), dashboard)}
	first := homeSnapshot(catalog, nil)
	if len(first.Centers) != 1 {
		t.Fatal("off tab seeded")
	}
	dashboard.Installed.Effective = "on"
	on := homeSnapshot(catalog, first.Centers)
	c := proto.CloneOf(on.Centers[1])
	if !c.Shown || !c.Seeded || c.Key != "dashboard/daily" || c.Placements[0].Widget != "dashboard/work" || c.Scope.Kinds[0] != "question" {
		t.Fatal(c)
	}
	c.Placements = c.Placements[:1]
	c.Scope.Kinds = []string{"merge"}
	saved, err := saveCenter(catalog, on.Centers, c)
	if err != nil {
		t.Fatal(err)
	}
	dashboard.Installed.Effective = "off"
	off := homeSnapshot(catalog, saved)
	if off.Centers[1].Shown || off.Widgets[len(off.Widgets)-1].Available {
		t.Fatal(off)
	}
	dashboard.Installed.Effective = "on"
	if next := homeSnapshot(catalog, off.Centers); !proto.Equal(c, next.Centers[1]) {
		t.Fatal("lost user layout", next.Centers[1])
	}
	dashboard.Manifest.Provides.Widgets[0].Sizes = []string{"L", "S"}
	if size := homeSnapshot(catalog, saved).Centers[1].Placements[0].Size; size != "S" {
		t.Fatal(size)
	}
	dashboard.Manifest.May = nil
	if c := homeSnapshot(catalog, saved).Centers[1]; len(c.Placements) != 0 {
		t.Fatal("exposed a collection without its grant", c)
	}
	dashboard.Installed = nil
	if len(homeSnapshot(catalog, saved).Centers) != 1 {
		t.Fatal("kept uninstalled dashboard")
	}
}

func TestHomePersonalCenters(t *testing.T) {
	t.Parallel()
	cat := &webv1.AddonCatalog{Addons: builtins()}
	for _, name := range []string{"", "Default", "a very long name for this dashboard"} {
		if _, err := createCenter(cat, nil, name, "own/test"); err == nil {
			t.Fatal("accepted", name)
		}
	}
	saved, err := createCenter(cat, nil, " Personal ", "own/test")
	if err != nil {
		t.Fatal(err)
	}
	c := proto.CloneOf(saved[1])
	c.Name = "tampered"
	c.Origin = "studio"
	c.Scope.RepositoryIds = []string{"repo-a"}
	c.Scope.Kinds = []string{"approval"}
	p := &webv1.WidgetPlacement{Widget: "studio/usage", Size: "S"}
	c.Placements = []*webv1.WidgetPlacement{p}
	next, err := saveCenter(cat, saved, c)
	if err != nil || next[1].Name != "Personal" || next[1].Origin != "person" || !proto.Equal(next[1].Scope, c.Scope) || len(saved[1].Placements) != 0 {
		t.Fatal(next, err)
	}
	for _, bad := range []*webv1.WidgetPlacement{p, nil, {Widget: "unknown", Size: "S"}, {Widget: "studio/needs-attention", Size: "S"}} {
		c.Placements = []*webv1.WidgetPlacement{p, bad}
		if _, err := saveCenter(cat, next, c); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatal("accepted placement", bad)
		}
	}
	c.Placements = nil
	c.Scope.Kinds = []string{"invented"}
	if _, err := saveCenter(cat, next, c); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatal(err)
	}
	if _, err := deleteCenter(next, "default"); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatal(err)
	}
	if left, err := deleteCenter(next, c.Key); err != nil || len(left) != 1 || left[0].Key != "default" {
		t.Fatal(left, err)
	}
}

func TestHomeCustomDimensions(t *testing.T) {
	t.Parallel()
	catalog := &webv1.AddonCatalog{Addons: builtins()}
	saved := homeSnapshot(catalog, nil).Centers
	c := proto.CloneOf(saved[0])
	p := c.Placements[0]
	p.Size, p.Columns, p.Height = "M", 9, 412
	next, err := saveCenter(catalog, saved, c)
	if err != nil || !proto.Equal(homeSnapshot(catalog, next).Centers[0], c) {
		t.Fatal("lost three-quarter layout", err)
	}
	for _, size := range [][2]uint32{{5, 412}, {9, 151}, {13, 152}, {9, 1201}, {12, 152}} {
		p.Columns, p.Height = size[0], size[1]
		if _, err = saveCenter(catalog, next, c); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatal("accepted", size)
		}
	}
}
