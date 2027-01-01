package repositoryimport

import (
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestCaptureScope(t *testing.T) {
	component := true
	screen := false
	script := &link.UiPageScript{Route: "/home", Selector: "button", Defaults: []*link.UiText{{Property: "Label"}}}
	if !ValidScript(component, script) || ValidScript(screen, script) {
		t.Fatal("component selector")
	}
	script.Selector = ""
	script.Defaults = nil
	script.Instances = []*link.UiInstance{{Key: "k", Selector: ".one", Overrides: []*link.UiText{{Property: "Label", Value: ""}}}}
	if !ValidScript(screen, script) || ValidScript(component, script) {
		t.Fatal("screen selector")
	}
	script.Selector = "aside"
	if !ValidScript(component, script) {
		t.Fatal("the component must be able to contain another component")
	}
	script.Selector = ""
	for _, name := range []string{"of", "x", "name", "constructor", "prototype", "two words", "with-dash"} {
		script.Instances[0].Overrides[0].Property = name
		if !ValidScript(screen, script) {
			t.Fatalf("rejected text property %q", name)
		}
	}
	script.Instances[0].Overrides = append(script.Instances[0].Overrides, &link.UiText{Property: "with-dash"})
	if ValidScript(screen, script) {
		t.Fatal("accepted duplicate property")
	}
	for _, name := range []string{"", " ", "bad\nname", strings.Repeat("x", 49)} {
		script.Instances[0].Overrides = []*link.UiText{{Property: name}}
		if ValidScript(screen, script) {
			t.Fatalf("accepted invalid property %q", name)
		}
	}
	script.Instances = nil
	script.Route = "//outside"
	if ValidScript(screen, script) {
		t.Fatal("external route")
	}
}
