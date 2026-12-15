package addonpkg

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Masterminds/semver/v3"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func semantics(m *webv1.Manifest) error {
	if !PublicID(m.Id) {
		return errors.New("addon.json: the id is reserved for built-in add-ons")
	}
	if (m.Kind != "widget" && m.Kind != "dashboard") || m.Key != nil || m.Run != nil || len(m.Network) != 0 {
		return errors.New("addon.json: only declarative widget and dashboard packages without a key, process or network access are supported")
	}
	for _, text := range []string{m.Name, m.By, m.Line} {
		if strings.TrimSpace(text) == "" || strings.ContainsFunc(text, unicode.IsControl) {
			return errors.New("addon.json: name, by and line must be plain text")
		}
	}
	for _, link := range []string{m.Links.GetSource(), m.Links.GetIssues(), m.Links.GetHome()} {
		if link != "" {
			uri, err := url.Parse(link)
			if err != nil || uri.Scheme != "https" || uri.Hostname() == "" || uri.User != nil {
				return errors.New("addon.json: links must use https without credentials")
			}
		}
	}
	if _, err := semver.StrictNewVersion(m.Version); err != nil {
		return errors.New("addon.json: invalid version")
	}
	if _, err := semver.NewConstraint(m.Studio); err != nil {
		return errors.New("addon.json: invalid studio version range")
	}
	needs := map[string]bool{}
	for _, need := range m.Needs {
		if needs[need.Id] || need.Id == m.Id {
			return errors.New("addon.json: needs cannot include duplicates or the add-on itself")
		}
		needs[need.Id] = true
		if need.Version != nil {
			if _, err := semver.NewConstraint(*need.Version); err != nil {
				return errors.New("addon.json: invalid needs version range")
			}
		}
	}
	for _, grant := range m.May {
		if !strings.HasSuffix(grant, ".read") || grant == "conversation.read" {
			return errors.New("addon.json: may can only grant read access to widget collections")
		}
	}
	widgets := map[string][]string{}
	for _, w := range m.Provides.Widgets {
		if widgets[w.Id] != nil {
			return errors.New("addon.json: repeated widget id")
		}
		widgets[w.Id] = w.Sizes
		if !slices.Contains(m.May, w.View.From+".read") {
			return fmt.Errorf("addon.json: The widget %q reads %s, which may does not grant.", w.Id, w.View.From)
		}
		if !fieldsOK(w.View) {
			return fmt.Errorf("addon.json: The widget %q references an invalid field in view for %s.", w.Id, w.View.From)
		}
	}
	if m.Kind == "dashboard" && len(m.Provides.Centers) == 0 {
		return errors.New("addon.json: a dashboard must provide a center")
	}
	centers := map[string]bool{}
	for _, c := range m.Provides.Centers {
		if centers[c.Id] || widgets[c.Id] != nil {
			return errors.New("addon.json: repeated center id")
		}
		centers[c.Id] = true
		for _, p := range c.Widgets {
			if prefix, _, external := strings.Cut(p.Widget, "/"); external {
				if prefix == "studio" {
					if !strings.Contains(studioSizes[p.Widget], p.Size) {
						return errors.New("addon.json: center refers to an unknown Studio widget or size")
					}
				} else if !needs[prefix] {
					return errors.New("addon.json: center refers to a widget outside needs")
				}
			} else if !slices.Contains(widgets[p.Widget], p.Size) {
				return errors.New("addon.json: center refers to an unknown widget or size")
			}
		}
	}
	return nil
}

var studioSizes = map[string]string{
	"studio/needs-attention": "ML", "studio/recommendations": "ML", "studio/working-now": "SML", "studio/coming-up": "SML",
	"studio/waiting-on-you": "SML", "studio/workflow-runs": "SML", "studio/usage": "SML",
}
var collections = map[string]string{
	"requests": "title kind repository project agent asked answered",
	"agents":   "name role state project",
	"projects": "name repository stage",
	"sprints":  "name project phase",
	"tasks":    "title project sprint state",
	"runs":     "name repository project branch state started ended passed_tests failed_tests",
	"usage":    "group tokens cost",
}
var placeholder = regexp.MustCompile(`\{([^{}]*)\}`)

func fieldsOK(v *webv1.View) bool {
	fields := strings.Fields(collections[v.From])
	field := func(f string) bool { return slices.Contains(fields, f) }
	number := func(f string) bool {
		return field(f) && (f == "cost" || f == "tokens" || f == "passed_tests" || f == "failed_tests")
	}
	validText := func(text string) bool {
		for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
			if !field(m[1]) {
				return false
			}
		}
		return true
	}
	for _, c := range v.Where {
		if !field(c.Field) {
			return false
		}
	}
	for _, s := range v.Sort {
		if !field(s.Field) {
			return false
		}
	}
	if v.Tone != nil && !field(v.Tone.Field) {
		return false
	}
	for _, d := range []*webv1.ViewDrawing{v.Small, v.Medium, v.Large} {
		if fig := d.GetFigure(); fig != nil {
			if f := fig.GetSum(); f != "" && !number(f) {
				return false
			}
			for _, c := range fig.GetCount().GetWhere() {
				if !field(c.Field) {
					return false
				}
			}
		}
		if list := d.GetList(); list != nil && (!validText(list.Text) || !validText(list.End)) {
			return false
		}
		for _, c := range d.GetTable().GetColumns() {
			if !validText(c.Value) {
				return false
			}
		}
		if b := d.GetBars(); b != nil && (!field(b.Label) || !number(b.Value)) {
			return false
		}
	}
	return true
}
