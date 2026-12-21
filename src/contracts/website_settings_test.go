package contracts_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestWebsiteSettingsKeepRequestAndEffectiveStateSeparate(t *testing.T) {
	t.Parallel()
	matchDescription(t, "testdata/golden/website-settings.txt")
	settings := (&lgtmv1.ServiceSettings{}).ProtoReflect().Descriptor().Fields()
	for _, name := range []protoreflect.Name{"site_enabled", "site_port", "site_check_interval_seconds"} {
		if field := settings.ByName(name); field == nil || !field.HasOptionalKeyword() {
			t.Errorf("%s must preserve the difference between omitted and explicitly set", name)
		}
	}
	view := (&lgtmv1.ServiceSettingsView{}).ProtoReflect().Descriptor().Fields()
	for _, name := range []protoreflect.Name{"effective_site_enabled", "effective_site_port", "site_apply_state", "effective_site_address"} {
		if view.ByName(name) == nil || settings.ByName(name) != nil {
			t.Errorf("%s must be read-only on the settings watch", name)
		}
	}
}
