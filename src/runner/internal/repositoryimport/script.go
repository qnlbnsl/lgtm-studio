package repositoryimport

import (
	"net/url"
	"regexp"
	"strings"

	pb "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

var placementEvidence = regexp.MustCompile("^(css|component|set):[a-f0-9]{64}$")
var questionPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var uiProperty = regexp.MustCompile(`^[^\p{Cc}]{1,48}$`)

// ValidScript checks preview navigation and editable properties on the runner.
// A component can place dependencies just as a screen can.
func ValidScript(component bool, script *pb.UiPageScript) bool {
	planned := len(script.GetInstances()) > 0 && script.Instances[0].GetPath() != ""
	if script.GetRoute() == "" || len(script.Clicks) > 12 || len(script.Instances) > 4096 || (!planned && len(script.Instances) > 512) || (planned && script.Observe) {
		return false
	}
	u, err := url.Parse(script.Route)
	if err != nil || len(script.Route) > 1200 || !strings.HasPrefix(script.Route, "/") || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "//") || strings.ContainsAny(u.Path, "\\\r\n\x00") {
		return false
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	if script.RootAnchor != "" || script.RootShape != "" {
		if !component || !validKey(script.RootShape) || script.RootAnchor != "source" && !anchorPattern.MatchString(script.RootAnchor) {
			return false
		}
	}
	if component {
		if strings.TrimSpace(script.Selector) == "" {
			return false
		}
	} else if script.Selector != "" || len(script.Defaults) > 0 {
		return false
	}
	valid := func(props []*pb.UiText) bool {
		seen := make(map[string]bool)
		for _, v := range props {
			if !uiProperty.MatchString(v.GetProperty()) || strings.TrimSpace(v.Property) == "" || seen[v.Property] {
				return false
			}
			seen[v.Property] = true
		}
		return len(props) <= 64
	}
	if len(script.NonComponents) > 4096 {
		return false
	}
	paths := map[string]bool{}
	for _, decision := range script.NonComponents {
		if decision == nil || !questionPattern.MatchString(decision.Question) || !validKey(decision.Reason) {
			return false
		}
		path := decision.Path
		if path != "*" && (path == "0" || len(path) > 512 || !pathPattern.MatchString(path)) {
			return false
		}
		// Two questions at one path can be a current and a stale
		// answer. Let the planner identify the stale one.
		path += ":" + decision.Question
		if paths[path] {
			return false
		}
		paths[path] = true
	}
	clear(paths)
	for _, i := range script.Instances {
		if !validKey(i.GetKey()) || !valid(i.Overrides) {
			return false
		}
		if planned {
			if i.Anchor == "mapping" {
				if strings.TrimSpace(i.Selector) == "" {
					return false
				}
			} else if i.Selector != "" || i.Anchor != "" && !placementEvidence.MatchString(i.Anchor) {
				return false
			}
			if i.Path == "0" || len(i.Path) > 512 || !pathPattern.MatchString(i.Path) || paths[i.Path] || len(i.Source) > 256 || !sourcePattern.MatchString(i.Source) || !validKey(i.Shape) {
				return false
			}
			paths[i.Path] = true
		} else if strings.TrimSpace(i.Selector) == "" || i.Path != "" || i.Source != "" || i.Shape != "" || i.Anchor != "" {
			return false
		}
	}
	return valid(script.Defaults)
}
