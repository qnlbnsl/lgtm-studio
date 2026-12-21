package addons

import (
	"testing"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestValidateWidgetPlacementsAgainstCatalog(t *testing.T) {
	t.Parallel()
	dep := &web.Addon{Id: "reports", Manifest: &web.Manifest{Provides: &web.AddonContributions{
		Widgets: []*web.ManifestWidget{{Id: "recent", Sizes: []string{"S"}}},
	}}}
	d := &state{catalog: &web.AddonCatalog{Addons: append(builtins(), dep)}}
	center := &web.ManifestCenter{}
	m := &web.Manifest{Needs: []*web.AddonNeed{{Id: "reports"}}, Provides: &web.AddonContributions{
		Centers: []*web.ManifestCenter{center}, Widgets: []*web.ManifestWidget{{Id: "top", Sizes: []string{"M"}}},
	}}
	for _, tc := range []struct {
		key, size string
		want      bool
	}{
		{"top", "M", true}, {"top", "L", false},
		{"reports/recent", "S", true}, {"reports/recent", "M", false}, {"reports/absent", "S", false},
		{"studio/needs-attention", "L", true}, {"studio/needs-attention", "S", false}, {"studio/missing", "M", false},
	} {
		center.Widgets = []*web.WidgetPlacement{{Widget: tc.key, Size: tc.size}}
		if err := d.validateWidgets(m); (err == nil) != tc.want {
			t.Errorf("%s/%s: %v", tc.key, tc.size, err)
		}
	}
	center.Widgets = []*web.WidgetPlacement{{Widget: "reports/recent", Size: "S"}}
	m.Needs = nil
	if d.validateWidgets(m) == nil {
		t.Fatal("accepted undeclared dependency")
	}
}
